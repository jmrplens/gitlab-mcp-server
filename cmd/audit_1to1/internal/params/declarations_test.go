// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package params

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestRouteMatches_ADeclaredRoute_NamesTheRoutesItSpells verifies the route
// a declaration names: the same verb, as many segments, and each segment the
// same text or a wildcard standing for any one.
func TestRouteMatches_ADeclaredRoute_NamesTheRoutesItSpells(t *testing.T) {
	cases := []struct {
		declared, route string
		want            bool
	}{
		{declared: "PUT /projects/:id/integrations/*", route: "PUT /projects/:id/integrations/slack", want: true},
		{declared: "GET /groups/:id/(-/)search", route: "GET /groups/:id/(-/)search", want: true},
		{declared: "PUT /projects/:id/integrations/*", route: "POST /projects/:id/integrations/slack"},
		{declared: "PUT /projects/:id/integrations/*", route: "PUT /projects/:id/integrations/slack/extra"},
		{declared: "PUT /projects/:id/integrations/*", route: "PUT /groups/:id/integrations/slack"},
	}
	for _, tc := range cases {
		t.Run(tc.declared+" "+tc.route, func(t *testing.T) {
			if got := routeMatches(tc.declared, tc.route); got != tc.want {
				t.Errorf("routeMatches = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestAnswers_ACategory_AnswersOnlyTheClassesItMay verifies which findings a
// declaration answers: on its route and its param, or every param of the
// route; an upstream one an unmodeled param alone, so it goes stale when
// client-go models the param; a map input one a param an option struct
// models or a free map carries, and never one nothing can send; a
// declared-not-applied, webhook-payload, client-protocol, other-credential or
// deprecated-alias one a param no input offers, so an input that offers one
// is a finding again; and a category the table does not narrow any class,
// which staleDeclarations refuses a row for.
func TestAnswers_ACategory_AnswersOnlyTheClassesItMay(t *testing.T) {
	finding := func(param, class string) Finding {
		return Finding{Route: "GET /things", Param: param, Class: class}
	}
	cases := []struct {
		name        string
		declaration paramDeclaration
		finding     Finding
		want        bool
	}{
		{name: "upstream on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryUpstream}, finding: finding("p", ClassUnmodeled), want: true},
		{name: "upstream on a modeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryUpstream}, finding: finding("p", ClassNotOffered)},
		{name: "map input on a modeled param", declaration: paramDeclaration{Route: "GET /things", Param: anyParam, Category: categoryMapInput}, finding: finding("p", ClassNotOffered), want: true},
		{name: "map input on a free map", declaration: paramDeclaration{Route: "GET /things", Param: anyParam, Category: categoryMapInput}, finding: finding("p", ClassUnjudged), want: true},
		{name: "map input on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: anyParam, Category: categoryMapInput}, finding: finding("p", ClassUnmodeled)},
		{name: "not applied on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeclaredNotApplied}, finding: finding("p", ClassUnmodeled), want: true},
		{name: "not applied on a modeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeclaredNotApplied}, finding: finding("p", ClassNotOffered), want: true},
		{name: "not applied on an unjudged param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeclaredNotApplied}, finding: finding("p", ClassUnjudged), want: true},
		{name: "not applied on an offered param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeclaredNotApplied}, finding: finding("p", ClassOfferedUnrecorded)},
		{name: "webhook payload on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryWebhookPayload}, finding: finding("p", ClassUnmodeled), want: true},
		{name: "webhook payload on an offered param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryWebhookPayload}, finding: finding("p", ClassOfferedUnrecorded)},
		{name: "client protocol on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryClientProtocol}, finding: finding("p", ClassUnmodeled), want: true},
		{name: "client protocol on a modeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryClientProtocol}, finding: finding("p", ClassNotOffered), want: true},
		{name: "client protocol on an unjudged param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryClientProtocol}, finding: finding("p", ClassUnjudged), want: true},
		{name: "client protocol on an offered param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryClientProtocol}, finding: finding("p", ClassOfferedUnrecorded)},
		{name: "other credential on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryOtherCredential}, finding: finding("p", ClassUnmodeled), want: true},
		{name: "other credential on a modeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryOtherCredential}, finding: finding("p", ClassNotOffered), want: true},
		{name: "other credential on an unjudged param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryOtherCredential}, finding: finding("p", ClassUnjudged), want: true},
		{name: "other credential on an offered param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryOtherCredential}, finding: finding("p", ClassOfferedUnrecorded)},
		{name: "deprecated alias on an unmodeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeprecatedAlias}, finding: finding("p", ClassUnmodeled), want: true},
		{name: "deprecated alias on a modeled param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeprecatedAlias}, finding: finding("p", ClassNotOffered), want: true},
		{name: "deprecated alias on an unjudged param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeprecatedAlias}, finding: finding("p", ClassUnjudged), want: true},
		{name: "deprecated alias on an offered param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: categoryDeprecatedAlias}, finding: finding("p", ClassOfferedUnrecorded)},
		{name: "an unknown category on an offered param", declaration: paramDeclaration{Route: "GET /things", Param: "p", Category: "invented"}, finding: finding("p", ClassOfferedUnrecorded), want: true},
		{name: "another param", declaration: paramDeclaration{Route: "GET /things", Param: "q", Category: categoryDeclaredNotApplied}, finding: finding("p", ClassUnmodeled)},
		{name: "another route", declaration: paramDeclaration{Route: "GET /other", Param: "p", Category: categoryDeclaredNotApplied}, finding: finding("p", ClassUnmodeled)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.declaration.answers(tc.finding); got != tc.want {
				t.Errorf("answers = %t, want %t", got, tc.want)
			}
		})
	}
	declared := []paramDeclaration{{Route: "GET /things", Param: "q", Category: categoryUpstream}, cases[0].declaration}
	if index, answered := answer(declared, finding("p", ClassUnmodeled)); !answered || index != 1 {
		t.Errorf("answer = %d, %t; want the first declaration that answers, at 1", index, answered)
	}
	if _, answered := answer(declared, finding("z", ClassUnmodeled)); answered {
		t.Error("answer found a declaration for a param none names")
	}
}

// TestStaleDeclarations_EveryWayADeclarationFails_IsNamed verifies the gate:
// a declaration that answers nothing, names a category the table does not
// define or gives no reason, each named once and in order, while a used one
// of a known category with a reason holds.
func TestStaleDeclarations_EveryWayADeclarationFails_IsNamed(t *testing.T) {
	declared := []paramDeclaration{
		{Route: "GET /a", Param: "used", Category: categoryUpstream, Reason: "r"},
		{Route: "GET /a", Param: "unused", Category: categoryWebhookPayload, Reason: "r"},
		{Route: "GET /a", Param: "unknown", Category: "invented", Reason: "r"},
		{Route: "GET /a", Param: "silent", Category: categoryDeclaredNotApplied, Reason: " "},
		{Route: "GET /a", Param: "mapped", Category: categoryMapInput, Reason: "r"},
	}
	used := []bool{true, false, true, true, true}
	stale := staleDeclarations(declared, used)
	want := []string{
		"GET /a silent (declared-not-applied): gives no reason",
		"GET /a unknown (invented): names no category this table defines",
		"GET /a unused (webhook-payload): answers no finding",
	}
	if !slices.Equal(stale, want) {
		t.Errorf("stale =\n%s\nwant\n%s", strings.Join(stale, "\n"), strings.Join(want, "\n"))
	}
}

// categoriesAwaitingRows are the categories defined before any row names
// them, each for the findings a lot of issue 1599 declares with it. The lot
// that adds a category's first row removes the category here, which
// TestParamDeclarations_EveryEntryNamesACategoryAReasonAndOneParam demands,
// so the list empties as the lots land.
var categoriesAwaitingRows = []string{
	categoryClientProtocol,  // L08: the NuGet v2 $filter and id
	categoryOtherCredential, // L07: job_token on the artifact routes
	categoryDeprecatedAlias, // L06, L09, L12: the confidential of a note's creation
}

// TestParamDeclarations_EveryEntryNamesACategoryAReasonAndOneParam verifies
// the table's own shape: each entry a known category with a reason, no two
// entries naming one param of one route, which
// would leave the second answering nothing, and every category the table
// defines named by some entry, so the vocabulary holds no reason nothing
// is declared for, unless it awaits the lot that declares its first row, and
// one that awaits it named by none, so the wait ends with that row.
func TestParamDeclarations_EveryEntryNamesACategoryAReasonAndOneParam(t *testing.T) {
	seen := map[string]bool{}
	named := map[string]bool{}
	declared := paramDeclarations()
	for _, d := range declared {
		named[d.Category] = true
	}
	for _, category := range knownCategories {
		t.Run("category "+category, func(t *testing.T) {
			awaiting := slices.Contains(categoriesAwaitingRows, category)
			if !named[category] && !awaiting {
				t.Errorf("category %q is named by no declaration", category)
			}
			if named[category] && awaiting {
				t.Errorf("category %q is named by a declaration; remove it from categoriesAwaitingRows", category)
			}
		})
	}
	for _, category := range categoriesAwaitingRows {
		t.Run("awaiting "+category, func(t *testing.T) {
			if !slices.Contains(knownCategories, category) {
				t.Errorf("categoriesAwaitingRows names %q, which knownCategories does not define", category)
			}
		})
	}
	for _, d := range declared {
		key := d.Route + " " + d.Param
		t.Run(key, func(t *testing.T) {
			if !slices.Contains(knownCategories, d.Category) || strings.TrimSpace(d.Reason) == "" {
				t.Errorf("declaration = %+v, want a known category and a reason", d)
			}
			if seen[key] {
				t.Errorf("%s is declared twice", key)
			}
			seen[key] = true
		})
	}
}

// TestAnsweredClasses_EveryCategory_LeavesAnOfferedParamUnanswered verifies
// that every category the table defines narrows the classes it answers and
// that none answers an offered_unrecorded param: an input that offers a param
// can always send it, so what answers one is a test that sends it, a handler
// that stops dropping it, or the field withdrawn, never a declaration.
func TestAnsweredClasses_EveryCategory_LeavesAnOfferedParamUnanswered(t *testing.T) {
	for _, category := range knownCategories {
		t.Run(category, func(t *testing.T) {
			classes, narrowed := answeredClasses[category]
			if !narrowed {
				t.Fatalf("category %q has no entry in answeredClasses, so it would answer every class", category)
			}
			if slices.Contains(classes, ClassOfferedUnrecorded) {
				t.Errorf("category %q answers %s", category, ClassOfferedUnrecorded)
			}
		})
	}
}

// TestParamDeclarations_LotTables_FollowTheSharedRowsInLotOrder verifies the
// aggregation: the rows paramDeclarations holds itself first, then each lot's
// table in the order lotDeclarations names them, so a finding the shared rows
// and a lot both name is answered by the shared row, and an earlier lot's row
// before a later one's.
func TestParamDeclarations_LotTables_FollowTheSharedRowsInLotOrder(t *testing.T) {
	original := lotDeclarations
	t.Cleanup(func() { lotDeclarations = original })
	lotDeclarations = nil
	shared := paramDeclarations()
	first := paramDeclaration{Route: "GET /first", Param: "p", Category: categoryUpstream, Reason: "r"}
	second := paramDeclaration{Route: "GET /second", Param: "p", Category: categoryUpstream, Reason: "r"}
	third := paramDeclaration{Route: "GET /second", Param: "q", Category: categoryUpstream, Reason: "r"}
	lotDeclarations = []func() []paramDeclaration{
		func() []paramDeclaration { return []paramDeclaration{first} },
		func() []paramDeclaration { return nil },
		func() []paramDeclaration { return []paramDeclaration{second, third} },
	}
	got := paramDeclarations()
	want := slices.Concat(shared, []paramDeclaration{first, second, third})
	if !slices.Equal(got, want) {
		t.Errorf("paramDeclarations() ends with %+v, want the shared rows then %+v", got[len(shared):], want[len(shared):])
	}
}

// TestLotDeclarations_EveryLot_IsAppendedOnce verifies that the twelve lot
// tables are each appended, and once: a lot left out would answer nothing
// however many rows it holds, and one named twice would have its second copy
// answer nothing and fail the gate as stale.
func TestLotDeclarations_EveryLot_IsAppendedOnce(t *testing.T) {
	lots := map[string]func() []paramDeclaration{
		"L01 settings": settingsDeclarations, "L02 projects": projectsDeclarations,
		"L03 imports": importsDeclarations, "L04 groups": groupsDeclarations,
		"L05 users": usersDeclarations, "L06 issues": issuesDeclarations,
		"L07 delivery": deliveryDeclarations, "L08 packages": packagesDeclarations,
		"L09 security": securityDeclarations, "L10 admin": adminDeclarations,
		"L11 search": searchDeclarations, "L12 content": contentDeclarations,
	}
	if len(lotDeclarations) != len(lots) {
		t.Errorf("lotDeclarations names %d tables, want %d", len(lotDeclarations), len(lots))
	}
	for name, lot := range lots {
		t.Run(name, func(t *testing.T) {
			count := 0
			for _, appended := range lotDeclarations {
				if reflect.ValueOf(appended).Pointer() == reflect.ValueOf(lot).Pointer() {
					count++
				}
			}
			if count != 1 {
				t.Errorf("lotDeclarations names the table %d times, want once", count)
			}
		})
	}
}

// TestStaleDeclarations_AnEmptyLotTable_HasNoStaleRow verifies that a lot
// whose table holds no rows yet fails nothing: staleness is a property of a
// row, so an empty table, as every lot's is before the lot lands, holds none.
func TestStaleDeclarations_AnEmptyLotTable_HasNoStaleRow(t *testing.T) {
	if stale := staleDeclarations(nil, nil); len(stale) != 0 {
		t.Errorf("staleDeclarations(nil, nil) = %v, want none", stale)
	}
	original := lotDeclarations
	t.Cleanup(func() { lotDeclarations = original })
	lotDeclarations = nil
	shared := len(paramDeclarations())
	lotDeclarations = []func() []paramDeclaration{func() []paramDeclaration { return nil }}
	if got := len(paramDeclarations()); got != shared {
		t.Errorf("an empty lot table adds %d rows, want none", got-shared)
	}
}
