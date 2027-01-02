// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// tierParamsInput is an input whose fields ask for each tier, one of them a
// field a compatibility alias resolves to.
type tierParamsInput struct {
	ProjectID string `json:"project_id"`
	Name      string `json:"name,omitempty"`
	Assignee  int64  `json:"assignee_id,omitempty" tier:"premium"`
	Health    string `json:"health_status,omitempty" tier:"Ultimate"`
}

// tierParamsRoute is a route over tierParamsInput as a Free catalog prunes it.
func tierParamsRoute(ran *int) ActionRoute {
	route := RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ tierParamsInput) (testOutput, error) {
		*ran++
		return testOutput{Result: "ran"}, nil
	})
	route.TierPruned = TierPrunedFields(reflect.TypeFor[tierParamsInput](), edition.Free, edition.BuildEnterprise)
	return route
}

// TestTierPrunedFields_NamesWhatAskForAHigherTier verifies the fields the
// catalog prunes at a tier, each with the tier it asks for, and none at a
// tier that serves them all.
func TestTierPrunedFields_NamesWhatAskForAHigherTier(t *testing.T) {
	rt := reflect.TypeFor[tierParamsInput]()
	cases := []struct {
		tier edition.Tier
		want map[string]string
	}{
		{tier: edition.Free, want: map[string]string{"assignee_id": "premium", "health_status": "ultimate"}},
		{tier: edition.Premium, want: map[string]string{"health_status": "ultimate"}},
		{tier: edition.Ultimate, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.tier.String(), func(t *testing.T) {
			if got := TierPrunedFields(rt, tc.tier, edition.BuildEnterprise); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("TierPrunedFields(%s) = %v, want %v", tc.tier, got, tc.want)
			}
		})
	}
}

// TestTierPrunedParams_ReadsTheCallAfterItsAliases verifies which params of
// a call a route refuses for their tier: the pruned ones, sorted, after the
// compatibility aliases are resolved and the meta keys stripped, and none
// for a call sending none, for no params, and for a route nothing was pruned
// from.
func TestTierPrunedParams_ReadsTheCallAfterItsAliases(t *testing.T) {
	ran := 0
	route := tierParamsRoute(&ran)
	cases := []struct {
		name   string
		route  ActionRoute
		params map[string]any
		want   []string
	}{
		{name: "two pruned", route: route, params: map[string]any{"project_id": "1", "health_status": "x", "assignee_id": 5}, want: []string{"assignee_id", "health_status"}},
		{name: "an alias of a served param", route: route, params: map[string]any{"project_path": "1", "name": "x"}},
		{name: "the confirmation key", route: route, params: map[string]any{"project_id": "1", "confirm": true}},
		{name: "no params", route: route},
		{name: "a route nothing was pruned from", route: ActionRoute{}, params: map[string]any{"assignee_id": 5}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedParams(tc.route, tc.params); !slices.Equal(got, tc.want) {
				t.Errorf("TierPrunedParams() = %v, want %v", got, tc.want)
			}
		})
	}
}

// tierNestedEntry is one entry of a list with a paid member, and one of its
// own kind below it, as a self-referring input has.
type tierNestedEntry struct {
	UserID int64             `json:"user_id,omitempty"`
	RoleID *int64            `json:"role_id,omitempty" tier:"ultimate"`
	Below  []tierNestedEntry `json:"below,omitempty"`
}

// tierNestedFilters is an object with a paid member and an object below it.
type tierNestedFilters struct {
	Search string             `json:"search,omitempty"`
	Weight string             `json:"weight,omitempty" tier:"premium"`
	Fields []string           `json:"fields,omitempty" tier:"premium"`
	Not    *tierNestedFilters `json:"not,omitempty"`
}

// tierNestedInput is an input whose paid members sit below its root.
type tierNestedInput struct {
	Name    string             `json:"name,omitempty"`
	Filters *tierNestedFilters `json:"filters,omitempty"`
	Push    []tierNestedEntry  `json:"push,omitempty"`
	Whole   *tierNestedFilters `json:"whole,omitempty" tier:"premium"`
	Labels  map[string]string  `json:"labels,omitempty"`
	Count   *int               `json:"count,omitempty"`
}

// TestTierPrunedParams_AnotherSpellingOfAMember_IsReadAsTheHandlerDecodesIt
// verifies a paid member the decoder fills from another spelling is found: the
// access level of a list's entry given as a role alone, by name or number, as
// one of its aliases, and as an object sent for the list; and that an entry
// that names something else is let through.
func TestTierPrunedParams_AnotherSpellingOfAMember_IsReadAsTheHandlerDecodesIt(t *testing.T) {
	type entry struct {
		UserID      int64 `json:"user_id,omitempty"`
		AccessLevel *int  `json:"access_level,omitempty" tier:"premium"`
	}
	type input struct {
		Push []entry `json:"allowed_to_push,omitempty"`
	}
	rt := reflect.TypeFor[input]()
	route := ActionRoute{InputType: rt, TierPruned: TierPrunedFields(rt, edition.Free, edition.BuildEnterprise)}
	for _, tc := range []struct {
		name string
		push any
		want []string
	}{
		{"a role by name", []any{map[string]any{"user_id": 1}, "maintainer"}, []string{"allowed_to_push[1].access_level"}},
		{"a role by number", []any{40}, []string{"allowed_to_push[0].access_level"}},
		{"a role in place of the list", "maintainer", []string{"allowed_to_push[0].access_level"}},
		{"an alias of the member", []any{map[string]any{"group_access_level": 40}}, []string{"allowed_to_push[0].access_level"}},
		{"an alias in an object sent for the list", map[string]any{"deploy_access_level": 40}, []string{"allowed_to_push[0].access_level"}},
		{"another member", []any{map[string]any{"user_id": 1}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedParams(route, map[string]any{"allowed_to_push": tc.push}); !slices.Equal(got, tc.want) {
				t.Errorf("TierPrunedParams() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestTierPrunedFields_NestedMembers_AreNamedByTheirPath verifies the fields
// pruned below the root: each by its path, a list's entries as [], through
// pointers and lists, once for a type that holds itself, with nothing named
// below a field pruned whole.
func TestTierPrunedFields_NestedMembers_AreNamedByTheirPath(t *testing.T) {
	rt := reflect.TypeFor[tierNestedInput]()
	free := map[string]string{
		"filters.weight": "premium", "filters.fields": "premium", "push[].role_id": "ultimate", "whole": "premium",
	}
	for _, tc := range []struct {
		tier edition.Tier
		want map[string]string
	}{
		{edition.Free, free},
		{edition.Premium, map[string]string{"push[].role_id": "ultimate"}},
		{edition.Ultimate, nil},
	} {
		t.Run(tc.tier.String(), func(t *testing.T) {
			if got := TierPrunedFields(rt, tc.tier, edition.BuildEnterprise); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("TierPrunedFields(%s) = %v, want %v", tc.tier, got, tc.want)
			}
		})
	}
	if got := TierPrunedFields(nil, edition.Free, edition.BuildEnterprise); got != nil {
		t.Errorf("TierPrunedFields(nil) = %v, want nil", got)
	}
}

// TestTierPrunedParams_NestedMembers_AreReadWhereTheCallGivesThem verifies
// which members below the root a call is refused for: each by the path the
// call gives it at, in an object, in any entry of a list, in an object sent
// for a list and under another case of its name, a zero included; and that a
// member given as null, as an empty text or as an empty list, which the
// handler sends nothing of, is let through, as is a value that is no object.
func TestTierPrunedParams_NestedMembers_AreReadWhereTheCallGivesThem(t *testing.T) {
	route := ActionRoute{
		InputType:  reflect.TypeFor[tierNestedInput](),
		TierPruned: TierPrunedFields(reflect.TypeFor[tierNestedInput](), edition.Free, edition.BuildEnterprise),
	}
	filters := func(name string, value any) map[string]any {
		return map[string]any{"name": "x", "filters": map[string]any{"search": "y", name: value}}
	}
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   []string
	}{
		{"a member of an object", filters("weight", "3"), []string{"filters.weight"}},
		{"another case of its name", filters("Weight", "3"), []string{"filters.weight"}},
		{"two cases of its name", map[string]any{"filters": map[string]any{"weight": "3", "WEIGHT": "4"}}, []string{"filters.weight"}},
		{"a list", filters("fields", []any{"a"}), []string{"filters.fields"}},
		{"the entries of a list", map[string]any{"push": []any{map[string]any{"user_id": 1}, map[string]any{"role_id": 2}, map[string]any{"role_id": 0}}}, []string{"push[1].role_id", "push[2].role_id"}},
		{"an object sent for a list", map[string]any{"push": map[string]any{"role_id": 2}}, []string{"push[0].role_id"}},
		{"a field pruned whole, whatever it holds", map[string]any{"whole": nil}, []string{"whole"}},
		{"served members alone", filters("search", "z"), nil},
		{"a null", filters("weight", nil), nil},
		{"an empty text", filters("weight", ""), nil},
		{"an empty list", filters("fields", []any{}), nil},
		{"a null object", map[string]any{"filters": nil, "push": nil}, nil},
		{"a text for an object", map[string]any{"filters": `{"weight":"3"}`, "push": `[{"role_id":2}]`}, nil},
		{"a free-form map", map[string]any{"labels": map[string]any{"weight": "3"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedParams(route, tc.params); !slices.Equal(got, tc.want) {
				t.Errorf("TierPrunedParams() = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("a param that does not decode", func(t *testing.T) {
		params := map[string]any{"count": "1e400", "filters": map[string]any{"weight": "3"}}
		if got := TierPrunedParams(route, params); !slices.Equal(got, []string{"filters.weight"}) {
			t.Errorf("TierPrunedParams() = %v, want the tier told beside a number that does not fit", got)
		}
	})
	t.Run("a list of many entries is named by its first ones", func(t *testing.T) {
		entries := slices.Repeat([]any{map[string]any{"role_id": 2}}, 200)
		got := TierPrunedParams(route, map[string]any{"push": entries, "whole": 1})
		if len(got) != nestedParamsNamed+1 || got[0] != "push[0].role_id" || !slices.Contains(got, "whole") {
			t.Errorf("TierPrunedParams() = %v, want the first %d entries and the other param", got, nestedParamsNamed)
		}
	})
	t.Run("the refusal words the tier of each path", func(t *testing.T) {
		text := refusalText(TierPrunedParamsRefusal("demo/run", route, []string{"filters.weight", "push[12].role_id"}, edition.Served{Tier: edition.Free, Pinned: true, Build: edition.BuildEnterprise}, true))
		if !strings.Contains(text, `param "filters.weight" needs GitLab Premium or Ultimate and param "push[12].role_id" needs GitLab Ultimate`) {
			t.Errorf("refusal = %q, want each path with its tier", text)
		}
	})
}

// TestTierPrunedParams_PathsThroughOneParam_AreEachSpelledAsTheyAre verifies
// that paths which meet in one param of a call, one through its entries, one
// without them and one under another case, are each named the way they spell
// it, since that is how the refusal finds what each needs.
func TestTierPrunedParams_PathsThroughOneParam_AreEachSpelledAsTheyAre(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{"rows[].role": "premium", "rows[].level": "premium", "rows.role": "premium", "Rows.role": "premium"}}
	params := map[string]any{"rows": []any{map[string]any{"user": 1}, map[string]any{"role": 2, "level": 3}}}
	if got, want := TierPrunedParams(route, params), []string{"Rows.role", "rows.role", "rows[1].level", "rows[1].role"}; !slices.Equal(got, want) {
		t.Errorf("TierPrunedParams() = %v, want %v", got, want)
	}
}

// TestTierPrunedParams_NumbersAmongTheValuesOfOneParam_AreEachFound verifies
// that a param whose paths name two numbers and a text finds each of them in a
// call, in whichever order the paths are read.
func TestTierPrunedParams_NumbersAmongTheValuesOfOneParam_AreEachFound(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{
		ValuePath("access_level", "5"): "premium", ValuePath("access_level", "25"): "ultimate", ValuePath("access_level", "admin"): "premium",
	}}
	for _, tc := range []struct {
		name  string
		given any
		want  []string
	}{
		{"the first number", float64(5), []string{"access_level=5"}},
		{"the second number", float64(25), []string{"access_level=25"}},
		{"the text", "ADMIN", []string{"access_level=admin"}},
		{"a number the instance takes", float64(30), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedParams(route, map[string]any{"access_level": tc.given}); !slices.Equal(got, tc.want) {
				t.Errorf("TierPrunedParams() = %v, want %v", got, tc.want)
			}
		})
	}
}

// prunedPathsRoute is a route whose instance does not serve count members of
// its settings object, as many as a Community Edition one lacks of the
// settings of an instance.
func prunedPathsRoute(count int) ActionRoute {
	route := ActionRoute{TierPruned: make(map[string]string, count)}
	for i := range count {
		route.TierPruned["settings.paid_member_"+strconv.Itoa(i)] = "premium"
	}
	return route
}

// manyKeys is an object of count members no path names.
func manyKeys(count int) map[string]any {
	object := make(map[string]any, count)
	for i := range count {
		object["k"+strconv.Itoa(i)] = 1
	}
	return object
}

// TestTierPruned_ManyPathsAndManyKeys_MeetEachKeyOnce verifies the cost of the
// check, and of what takes the empty members out after it, grows with what a
// call gives and not with its keys times the paths of the route: with this
// many of both, meeting every key for every path takes hundreds of times as
// long as one pass, which is what a route of one path measures.
func TestTierPruned_ManyPathsAndManyKeys_MeetEachKeyOnce(t *testing.T) {
	const paths, keys = 2_000, 50_000
	params := map[string]any{"settings": manyKeys(keys)}
	for name, read := range map[string]func(ActionRoute){
		"the check": func(route ActionRoute) {
			if got := TierPrunedParams(route, params); got != nil {
				t.Errorf("TierPrunedParams() = %v, want none", got)
			}
		},
		"what takes the empty ones out": func(route ActionRoute) {
			if DropEmptyTierPruned(route, params) {
				t.Error("DropEmptyTierPruned() removed a member, want none")
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			one, all := fastestOf(5, func() { read(prunedPathsRoute(1)) }), fastestOf(5, func() { read(prunedPathsRoute(paths)) })
			if all > 20*one {
				t.Errorf("%d paths took %s and one path %s, want the time of one pass over the params", paths, all, one)
			}
		})
	}
}

// prunedValuesRoute is a route whose instance does not have count values of
// its include list.
func prunedValuesRoute(count int) ActionRoute {
	route := ActionRoute{TierPruned: make(map[string]string, count)}
	for i := range count {
		route.TierPruned[ListValuePath("include", "PAID_VALUE_"+strconv.Itoa(i))] = "premium"
	}
	return route
}

// TestTierPrunedParams_ManyValuesAndManyEntries_MeetEachEntryOnce verifies the
// same of a list: its entries are met once whatever number of its values the
// instance lacks.
func TestTierPrunedParams_ManyValuesAndManyEntries_MeetEachEntryOnce(t *testing.T) {
	const values, entries = 2_000, 200_000
	for _, tc := range []struct {
		name  string
		entry any
	}{{"texts", "SERVED"}, {"numbers", float64(30)}} {
		t.Run(tc.name, func(t *testing.T) {
			params := map[string]any{"include": slices.Repeat([]any{tc.entry}, entries)}
			read := func(route ActionRoute) func() {
				return func() {
					if got := TierPrunedParams(route, params); got != nil {
						t.Errorf("TierPrunedParams() = %v, want none", got)
					}
				}
			}
			one, all := fastestOf(5, read(prunedValuesRoute(1))), fastestOf(5, read(prunedValuesRoute(values)))
			if all > 20*one {
				t.Errorf("%d values took %s and one value %s, want the time of one pass over the entries", values, all, one)
			}
		})
	}
}

// TestTierPrunedParams_TwoSpellingsOfOneValue_AreBothNamed verifies that two
// values of a param that differ in case alone are both named by a call that
// gives either, as each is a path of its own.
func TestTierPrunedParams_TwoSpellingsOfOneValue_AreBothNamed(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{"sort=weight": "premium", "sort=WEIGHT": "ultimate"}}
	if got, want := TierPrunedParams(route, map[string]any{"sort": "Weight"}), []string{"sort=WEIGHT", "sort=weight"}; !slices.Equal(got, want) {
		t.Errorf("TierPrunedParams() = %v, want %v", got, want)
	}
}

// TestTierPrunedParams_APlainValuePathGivenAnotherShape_NamesNothing verifies
// that a path about the one value of a param that takes no list is judged on
// what the param holds, so a list or an object given for it, which the handler
// refuses, is not read as the value it holds.
func TestTierPrunedParams_APlainValuePathGivenAnotherShape_NamesNothing(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{"sort=WEIGHT": "premium", "sort.by": "premium"}}
	for name, value := range map[string]any{
		"a list":    []any{"WEIGHT"},
		"an object": map[string]any{"WEIGHT": "WEIGHT"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := TierPrunedParams(route, map[string]any{"sort": value}); got != nil {
				t.Errorf("TierPrunedParams() = %v, want none", got)
			}
		})
	}
}

// fastestOf is the shortest of as many runs of read, the one the rest of the
// machine disturbed least. It is never under a millisecond: the clock of
// Windows can stand still for a whole run of less, and any time is many times
// a zero.
func fastestOf(runs int, read func()) time.Duration {
	fastest := time.Duration(1<<63 - 1)
	for range runs {
		start := time.Now()
		read()
		fastest = min(fastest, time.Since(start))
	}
	return max(fastest, time.Millisecond)
}

// BenchmarkTierPrunedParams_AFullBody measures the check on the most a request
// body of 4 MiB has room for, against as many paths as the instance settings
// have on Community Edition. Each has to stay near what decoding the same
// params costs, which the handler pays again.
func BenchmarkTierPrunedParams_AFullBody(b *testing.B) {
	const many, paths = 430_000, 256
	route := prunedPathsRoute(paths)
	route.TierPruned["rows[].role_id"] = "ultimate"
	maps.Copy(route.TierPruned, prunedValuesRoute(20).TierPruned)
	junk := manyKeys(many)
	for name, params := range map[string]map[string]any{
		"unknown keys of an object": {"settings": junk},
		"unknown keys of the root":  junk,
		"the entries of a list":     {"rows": slices.Repeat([]any{map[string]any{"user_id": 1}}, many)},
		"the values of a list":      {"include": slices.Repeat([]any{"a"}, 2*many)},
		"a list of numbers":         {"include": slices.Repeat([]any{float64(1)}, 4*many)},
	} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				TierPrunedParams(route, params)
			}
		})
	}
}

// TestDropEmptyTierPruned_RemovesWhatTheCheckLetsThrough verifies which
// members are taken out of a call before a schema that does not hold them
// judges it: a paid one below the root that says nothing, in an object, in
// any entry of a list and under another case of its name. A served member, a
// paid one that holds a value and a param of the root stay as they were sent.
func TestDropEmptyTierPruned_RemovesWhatTheCheckLetsThrough(t *testing.T) {
	route := ActionRoute{
		InputType:  reflect.TypeFor[tierNestedInput](),
		TierPruned: TierPrunedFields(reflect.TypeFor[tierNestedInput](), edition.Free, edition.BuildEnterprise),
	}
	route.TierPruned["filters.not.weight"] = "premium"
	for _, tc := range []struct {
		name    string
		params  map[string]any
		want    map[string]any
		dropped bool
	}{
		{
			"a null, an empty text and an empty list",
			map[string]any{"name": "", "Filters": map[string]any{"search": "", "Weight": "", "WEIGHT": nil, "fields": []any{}}},
			map[string]any{"name": "", "Filters": map[string]any{"search": ""}},
			true,
		},
		{
			"an object below an object",
			map[string]any{"filters": map[string]any{"not": map[string]any{"weight": nil}}},
			map[string]any{"filters": map[string]any{"not": map[string]any{}}},
			true,
		},
		{
			"the entries of a list",
			map[string]any{"push": []any{map[string]any{"user_id": nil, "role_id": nil}, "maintainer", map[string]any{"role_id": 2}}},
			map[string]any{"push": []any{map[string]any{"user_id": nil}, "maintainer", map[string]any{"role_id": 2}}},
			true,
		},
		{
			"members that hold a value",
			map[string]any{"filters": map[string]any{"weight": "3", "fields": []any{"a"}}},
			map[string]any{"filters": map[string]any{"weight": "3", "fields": []any{"a"}}},
			false,
		},
		{"a param of the root", map[string]any{"whole": nil}, map[string]any{"whole": nil}, false},
		{"a null object", map[string]any{"filters": nil, "push": nil}, map[string]any{"filters": nil, "push": nil}, false},
		{"no params", nil, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if dropped := DropEmptyTierPruned(route, tc.params); dropped != tc.dropped || !reflect.DeepEqual(tc.params, tc.want) {
				t.Errorf("DropEmptyTierPruned() = %t and left %v, want %t and %v", dropped, tc.params, tc.dropped, tc.want)
			}
		})
	}
}

// TestDropEmptyTierPruned_ARouteThatLeavesNothingOut_KeepsTheCall verifies
// that the call of a route whose schema holds every field is given back as it
// came, the members that say nothing included.
func TestDropEmptyTierPruned_ARouteThatLeavesNothingOut_KeepsTheCall(t *testing.T) {
	params := map[string]any{"filters": map[string]any{"weight": nil}}
	if DropEmptyTierPruned(ActionRoute{}, params) || !reflect.DeepEqual(params, map[string]any{"filters": map[string]any{"weight": nil}}) {
		t.Errorf("DropEmptyTierPruned() changed the call to %v, want it kept", params)
	}
}

// TestTierPrunedRoots_NamesTheParamsAPrunedFieldSitsIn verifies the names of
// the root a reader of a call's names alone has to look for.
func TestTierPrunedRoots_NamesTheParamsAPrunedFieldSitsIn(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{"weight": "premium", "filters.weight": "premium", "filters.not.weight": "premium", "push[].role_id": "ultimate"}}
	if got, want := TierPrunedRoots(route), []string{"filters", "push", "weight"}; !slices.Equal(got, want) {
		t.Errorf("TierPrunedRoots() = %v, want %v", got, want)
	}
}

// TestDroppableRoots_NamesTheParamsAMemberIsTakenOutOf verifies that only a
// root param a droppable member sits in is named: not one refused whatever it
// holds, not one the instance lacks a value of, and not one with a member whose
// null is a value.
func TestDroppableRoots_NamesTheParamsAMemberIsTakenOutOf(t *testing.T) {
	route := ActionRoute{
		TierPruned: map[string]string{
			"weight": "premium", "filters.weight": "premium", "push[].role_id": "ultimate", "sort=WEIGHT": "premium",
			"include[]=status": "premium", "rows[].type=EPIC": "premium", "settings.forwarding": "premium",
		},
		MemberNeeds: map[string]string{"settings.forwarding": "premium", "sort=WEIGHT": "premium", "include[]=status": "premium", "rows[].type=EPIC": "premium"},
	}
	if got, want := DroppableRoots(route), []string{"filters", "push"}; !slices.Equal(got, want) {
		t.Errorf("DroppableRoots() = %v, want %v", got, want)
	}
}

// TestTierPrunedParams_ANumberAmongTextValues_IsStillFound verifies that a
// number a call gives is judged where the paths name one beside the texts, and
// names nothing where they name texts alone.
func TestTierPrunedParams_ANumberAmongTextValues_IsStillFound(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{"level[]=PLANNER": "premium", "level[]=5": "premium", "sort[]=WEIGHT": "premium"}}
	params := map[string]any{"level": []any{float64(30), float64(5)}, "sort": []any{float64(5)}}
	if got, want := TierPrunedParams(route, params), []string{"level[1]=5"}; !slices.Equal(got, want) {
		t.Errorf("TierPrunedParams() = %v, want %v", got, want)
	}
}

// TestPrunedReading_NumbersWhereThePathsNameTexts_AreNotSpelled holds what the
// reading spends on a list of numbers given to a param whose paths name texts
// alone: nothing for each. Spelling one to compare it allocates, and changes no
// answer, so only the count tells whether it is done.
func TestPrunedReading_NumbersWhereThePathsNameTexts_AreNotSpelled(t *testing.T) {
	const entries = 1000
	numbers := make([]any, entries)
	for i := range numbers {
		numbers[i] = float64(1000 + i)
	}
	read := func(path string) float64 {
		params := newPrunedParams(ActionRoute{TierPruned: map[string]string{path: "premium"}})
		return testing.AllocsPerRun(10, func() {
			var reading prunedReading
			reading.object(params, map[string]any{"include": numbers})
		})
	}
	if spelled := read("include[]=5"); spelled < entries {
		t.Fatalf("a path that names a number allocated %.0f times over %d numbers, so the count does not tell a number that is spelled", spelled, entries)
	}
	if allocated := read("include[]=status"); allocated > entries/10 {
		t.Errorf("a path that names a text allocated %.0f times over %d numbers, want none of them spelled", allocated, entries)
	}
}

// TestTierPrunedParamsRefusal_WordsEachParamAndTheSessionTier pins the answer
// a tier-pruned param gets: what each needs, the tier the session was built
// for, pinned or detected, the way out, and, when nothing told the caller the
// session's tier, a clause that does not name it.
func TestTierPrunedParamsRefusal_WordsEachParamAndTheSessionTier(t *testing.T) {
	ran := 0
	route := tierParamsRoute(&ran)
	cases := []struct {
		name   string
		pruned []string
		tier   edition.Tier
		pinned bool
		known  bool
		want   string
	}{
		{
			name: "one param, a detected tier", pruned: []string{"assignee_id"}, tier: edition.Free, known: true,
			want: `demo/update: param "assignee_id" needs GitLab Premium or Ultimate, and this instance's tier was detected as GitLab Free, so the action's schema at this tier leaves it out and nothing was sent. If the instance is licensed for it, the detection was wrong: ask the operator to pin the tier with GITLAB_MCP_TIER or --tier. Send the call without it to run the action at this tier.`,
		},
		{
			name: "two params, a pinned Premium tier", pruned: []string{"assignee_id", "health_status"}, tier: edition.Premium, pinned: true, known: true,
			want: `demo/update: param "assignee_id" needs GitLab Premium or Ultimate and param "health_status" needs GitLab Ultimate, and this deployment is configured for GitLab Premium, so the action's schema at this tier leaves them out and nothing was sent. If the instance is licensed for them, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier. Send the call without them to run the action at this tier.`,
		},
		{
			name: "a tier nothing told", pruned: []string{"health_status"},
			want: `demo/update: param "health_status" needs GitLab Ultimate, and this session's tier does not serve it, so the action's schema at this tier leaves it out and nothing was sent. If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier. Send the call without it to run the action at this tier.`,
		},
		{
			name: "two params and a tier nothing told", pruned: []string{"assignee_id", "health_status"},
			want: `this session's tier does not serve them, so the action's schema at this tier leaves them out and nothing was sent. If the instance is licensed for them, ask the operator`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := TierPrunedParamsRefusal("demo/update", route, tc.pruned, edition.Served{Tier: tc.tier, Pinned: tc.pinned, Build: edition.BuildEnterprise}, tc.known)
			text := result.Content[0].(*mcp.TextContent).Text
			if !result.IsError || !strings.Contains(text, tc.want) {
				t.Errorf("TierPrunedParamsRefusal() = %q (error %t), want it to contain %q", text, result.IsError, tc.want)
			}
		})
	}
	t.Run("no param names no refusal", func(t *testing.T) {
		if refusal := TierPrunedParamsRefusal("demo/update", route, nil, edition.Served{Tier: edition.Free, Pinned: true, Build: edition.BuildEnterprise}, true); refusal != nil {
			t.Errorf("TierPrunedParamsRefusal(nil) = %+v, want nil", refusal)
		}
	})
	t.Run("an Ultimate session names Ultimate", func(t *testing.T) {
		if got := SessionTierClause(edition.Served{Tier: edition.Ultimate, Pinned: true, Build: edition.BuildEnterprise}); got != "this deployment is configured for GitLab Ultimate" {
			t.Errorf("SessionTierClause(Ultimate) = %q", got)
		}
	})
}

// TestMetaTool_TierPrunedParam_IsRefusedInEveryModeAndNeverRuns verifies the
// meta dispatcher refuses a param its action's tier left out with the tier,
// before the handler runs, in every parameter schema mode: in opaque mode,
// where nothing else holds the params, and in compact and full, where the
// action's definition would refuse it as unknown first. The session's tier is
// absent, as it is for a handler no call middleware stands in front of, so
// the answer does not name it.
func TestMetaTool_TierPrunedParam_IsRefusedInEveryModeAndNeverRuns(t *testing.T) {
	for _, mode := range []string{MetaParamSchemaOpaque, MetaParamSchemaCompact, MetaParamSchemaFull} {
		t.Run(mode, func(t *testing.T) {
			ran := 0
			text, refused := callMetaToolRoutes(t, mode, ActionMap{"update": tierParamsRoute(&ran)},
				map[string]any{"action": "update", "params": map[string]any{"project_id": "1", "assignee_id": 5}})
			if !refused || !strings.HasPrefix(text, `meta_modes/update: param "assignee_id" needs GitLab Premium or Ultimate, and this session's tier does not serve it`) || ran != 0 {
				t.Errorf("call = %q (refused %t, ran %d), want the tier refusal and no run", text, refused, ran)
			}
		})
	}
	t.Run("a served call runs", func(t *testing.T) {
		ran := 0
		if text, refused := callMetaToolRoutes(t, MetaParamSchemaCompact, ActionMap{"update": tierParamsRoute(&ran)},
			map[string]any{"action": "update", "params": map[string]any{"project_id": "1"}}); refused || ran != 1 {
			t.Errorf("call = %q (refused %t, ran %d), want it run", text, refused, ran)
		}
	})
}

// TestMakeMetaHandler_TierPrunedParam_NamesTheSessionTierItWasHanded verifies
// the dispatcher words the refusal with the tier the call middleware handed
// over ([WithSessionTier]).
func TestMakeMetaHandler_TierPrunedParam_NamesTheSessionTierItWasHanded(t *testing.T) {
	ran := 0
	handler := MakeMetaHandler("demo", ActionMap{"update": tierParamsRoute(&ran)}, nil)
	ctx := WithSessionTier(context.Background(), edition.Served{Tier: edition.Free, Build: edition.BuildEnterprise})
	result, _, err := handler(ctx, &mcp.CallToolRequest{}, MetaToolInput{Action: "update", Params: map[string]any{"project_id": "1", "assignee_id": 5}})
	if err != nil || !result.IsError || ran != 0 {
		t.Fatalf("handler = %+v, %v (ran %d), want a refusal and no run", result, err, ran)
	}
	if text := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "this instance's tier was detected as GitLab Free") {
		t.Errorf("handler text = %q, want the detected session tier named", text)
	}
}

// buildParamsInput is an input with a field of the Enterprise Edition build at
// its root and one in a list below it, beside one a tier decides and one whose
// build tag holds a value the tag does not take, which prunes nothing.
type buildParamsInput struct {
	ProjectID string             `json:"project_id"`
	Approvers []int64            `json:"approved_by_ids,omitempty" build:"ee"`
	Search    string             `json:"search,omitempty" build:"ce"`
	Weight    int64              `json:"weight,omitempty" tier:"premium"`
	Push      []buildParamsEntry `json:"push,omitempty"`
}

// buildParamsEntry is one entry of a list of it.
type buildParamsEntry struct {
	UserID int64 `json:"user_id,omitempty"`
	Level  *int  `json:"level,omitempty" build:"EE"`
}

// TestTierPrunedFields_TheBuildTag_IsReadAtFreeAlone verifies that a field of
// the Enterprise Edition build is pruned, at any depth, from an instance of
// Community Edition and from one whose build nobody read, and from no other: an
// Enterprise Edition one takes it without a license, and a paid tier runs on
// that build.
func TestTierPrunedFields_TheBuildTag_IsReadAtFreeAlone(t *testing.T) {
	rt := reflect.TypeFor[buildParamsInput]()
	withheld := map[string]string{"approved_by_ids": "ee", "push[].level": "ee", "weight": "premium"}
	for _, tc := range []struct {
		name  string
		tier  edition.Tier
		build edition.Build
		want  map[string]string
	}{
		{"Free on Community Edition", edition.Free, edition.BuildCommunity, withheld},
		{"Free on a build nobody read", edition.Free, edition.BuildUnknown, withheld},
		{"Free on Enterprise Edition", edition.Free, edition.BuildEnterprise, map[string]string{"weight": "premium"}},
		{"Premium on a build nobody read", edition.Premium, edition.BuildUnknown, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedFields(rt, tc.tier, tc.build); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("TierPrunedFields() = %v, want %v", got, tc.want)
			}
		})
	}
	if got, want := FieldBuilds(rt), map[string]string{"approved_by_ids": "ee", "search": "ce"}; !reflect.DeepEqual(got, want) {
		t.Errorf("FieldBuilds() = %v, want %v", got, want)
	}
}

// TestDropEmptyTierPruned_AMemberOfTheBuild_IsTakenOutAsAPaidOneIs verifies an
// empty member below the root that only the Enterprise Edition build has leaves
// a call for Community Edition, as an empty paid one does, while a value of it
// and the empty param of the root stay for the check to judge.
func TestDropEmptyTierPruned_AMemberOfTheBuild_IsTakenOutAsAPaidOneIs(t *testing.T) {
	rt := reflect.TypeFor[buildParamsInput]()
	route := ActionRoute{InputType: rt, TierPruned: TierPrunedFields(rt, edition.Free, edition.BuildCommunity)}
	params := map[string]any{"approved_by_ids": nil, "push": []any{map[string]any{"user_id": 1, "level": nil}, map[string]any{"level": 40}}}
	want := map[string]any{"approved_by_ids": nil, "push": []any{map[string]any{"user_id": 1}, map[string]any{"level": 40}}}
	if dropped := DropEmptyTierPruned(route, params); !dropped || !reflect.DeepEqual(params, want) {
		t.Errorf("DropEmptyTierPruned() = %t and left %v, want true and %v", dropped, params, want)
	}
	if got, still := TierPrunedParams(route, params), []string{"approved_by_ids", "push[1].level"}; !slices.Equal(got, still) {
		t.Errorf("TierPrunedParams() = %v, want %v", got, still)
	}
}

// TestTierPrunedParamsRefusal_ABuildParam_NamesTheBuildAndNoLicense pins the
// words of a refusal over the build: Community Edition is told which GitLab has
// the param and that no license is needed there, an instance whose build nobody
// read is told so with the way to have it read, and a call sending a paid param
// as well is told both, once each.
func TestTierPrunedParamsRefusal_ABuildParam_NamesTheBuildAndNoLicense(t *testing.T) {
	route := ActionRoute{TierPruned: map[string]string{"approved_by_ids": NeedsEnterpriseBuild, "weight": "premium"}}
	community := edition.Served{Build: edition.BuildCommunity}
	for _, tc := range []struct {
		name   string
		pruned []string
		served edition.Served
		want   string
	}{
		{
			name: "Community Edition", pruned: []string{"approved_by_ids"}, served: community,
			want: `demo/list: param "approved_by_ids" needs GitLab Enterprise Edition, and this GitLab is Community Edition, which does not have it, so the action's schema leaves it out and nothing was sent. GitLab Enterprise Edition has it, without a license as well. Send the call without it to run the action on this instance.`,
		},
		{
			name: "a paid param on Community Edition", pruned: []string{"weight"}, served: community,
			want: `demo/list: param "weight" needs GitLab Premium or Ultimate, and this GitLab is Community Edition, which takes no license, so the action's schema leaves it out and nothing was sent. GitLab Enterprise Edition has it with a license for that tier. Send the call without it to run the action on this instance.`,
		},
		{
			name: "both on Community Edition", pruned: []string{"approved_by_ids", "weight"}, served: community,
			want: `demo/list: param "approved_by_ids" needs GitLab Enterprise Edition and param "weight" needs GitLab Premium or Ultimate, and this GitLab is Community Edition, which takes no license, so the action's schema leaves them out and nothing was sent. GitLab Enterprise Edition has them with a license for that tier. Send the call without them to run the action on this instance.`,
		},
		{
			name: "a build nobody read", pruned: []string{"approved_by_ids"},
			want: `demo/list: param "approved_by_ids" needs GitLab Enterprise Edition, and this server could not read whether this GitLab is Community or Enterprise Edition, so the action's schema leaves it out and nothing was sent. The server asks the instance again while it runs; if this answer stays, ask the operator for a token that may read the instance's version. Send the call without it to run the action on this instance.`,
		},
		{
			name: "both on a build nobody read", pruned: []string{"approved_by_ids", "weight"},
			want: `this instance's tier was detected as GitLab Free, and this server could not read whether this GitLab is Community or Enterprise Edition, so the action's schema leaves them out and nothing was sent. For "weight": If the instance is licensed for it, the detection was wrong: ask the operator to pin the tier with GITLAB_MCP_TIER or --tier. For "approved_by_ids": The server asks the instance again`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := TierPrunedParamsRefusal("demo/list", route, tc.pruned, tc.served, true)
			if text := result.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, tc.want) {
				t.Errorf("TierPrunedParamsRefusal() = %q, want it to contain %q", text, tc.want)
			}
		})
	}
}

// TestTierPrunedParamsRefusal_AParamWithAnotherWay_NamesItAndNotTheBareCall
// verifies that a route that says what to do without a param it does not serve
// ends the refusal with that, once for every place of the param, and never with
// the call sent without it, which on such a route does something else than was
// asked. A param the route says nothing of keeps the usual ending.
func TestTierPrunedParamsRefusal_AParamWithAnotherWay_NamesItAndNotTheBareCall(t *testing.T) {
	const push, merge, bare = "Name the role with push_access_level.", "Name the role with merge_access_level.", "Send the call without"
	route := ActionRoute{TierPruned: map[string]string{
		"allowed_to_push[].access_level": NeedsEnterpriseBuild, "allowed_to_push[].user_id": "premium", "allowed_to_merge": NeedsEnterpriseBuild, "weight": "premium",
	}}.WithInsteadOfPruned(map[string]string{"allowed_to_push": push, "allowed_to_merge": merge})
	for _, tc := range []struct {
		name   string
		pruned []string
		ends   string
		silent []string
	}{
		{"a member of a list", []string{"allowed_to_push[1].access_level"}, " " + push, []string{bare, merge}},
		{"two places of one param", []string{"allowed_to_push[0].access_level", "allowed_to_push[1].user_id"}, "version. " + push, []string{bare, merge}},
		{"two params", []string{"allowed_to_merge", "allowed_to_push[0].access_level"}, merge + " " + push, []string{bare}},
		{"a param with none beside it", []string{"allowed_to_push[0].access_level", "weight"}, " " + push, []string{bare}},
		{"a param the route says nothing of", []string{"weight"}, bare + " it to run the action at this tier.", []string{push, merge}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := TierPrunedParamsRefusal("demo/protect", route, tc.pruned, edition.Served{}, true).Content[0].(*mcp.TextContent).Text
			if !strings.HasSuffix(text, tc.ends) {
				t.Errorf("TierPrunedParamsRefusal() = %q, want it to end with %q", text, tc.ends)
			}
			for _, unwanted := range tc.silent {
				if strings.Contains(text, unwanted) {
					t.Errorf("TierPrunedParamsRefusal() = %q, want it not to say %q", text, unwanted)
				}
			}
		})
	}
}

// memberNeedsInput is an input with a free-form object, whose keys no tag can
// give to a tier or a build.
type memberNeedsInput struct {
	Settings map[string]any `json:"settings"`
	Weight   int64          `json:"weight,omitempty" tier:"premium"`
}

// memberNeedsRoute is a route over memberNeedsInput with a member of each need,
// as a catalog at tier, for an instance running build, prunes it.
func memberNeedsRoute(tier edition.Tier, build edition.Build) ActionRoute {
	route := RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ memberNeedsInput) (testOutput, error) {
		return testOutput{}, nil
	}).WithMemberNeeds(map[string]string{
		"settings.maintenance_mode": NeedsEnterpriseBuild, "settings.npm_forwarding": "premium", "settings.push_protection": "ultimate",
	})
	route.TierPruned = TierPrunedInput(route, tier, build)
	return route
}

// TestTierPrunedInput_AMemberOfAFreeFormObject_IsPrunedLikeAField verifies that
// a declared member is pruned with the fields of the input, by the tier and the
// build each asks for, and that an instance that has them all prunes nothing.
func TestTierPrunedInput_AMemberOfAFreeFormObject_IsPrunedLikeAField(t *testing.T) {
	const build, premium, ultimate = "settings.maintenance_mode", "settings.npm_forwarding", "settings.push_protection"
	for _, tc := range []struct {
		name  string
		tier  edition.Tier
		build edition.Build
		want  map[string]string
	}{
		{"Community Edition", edition.Free, edition.BuildCommunity, map[string]string{"weight": "premium", build: "ee", premium: "premium", ultimate: "ultimate"}},
		{"a build nobody read", edition.Free, edition.BuildUnknown, map[string]string{"weight": "premium", build: "ee", premium: "premium", ultimate: "ultimate"}},
		{"Enterprise Edition without a license", edition.Free, edition.BuildEnterprise, map[string]string{"weight": "premium", premium: "premium", ultimate: "ultimate"}},
		{"Premium", edition.Premium, edition.BuildUnknown, map[string]string{ultimate: "ultimate"}},
		{"Ultimate", edition.Ultimate, edition.BuildEnterprise, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := memberNeedsRoute(tc.tier, tc.build).TierPruned; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("TierPrunedInput() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestTierPrunedParams_AMemberOfAFreeFormObject_IsRefusedWhateverItHolds
// verifies that a declared member is found under any case and whatever it
// holds, a null, an empty text and an empty list included, since each is a
// value the handler sends, and that one nobody declared is not.
func TestTierPrunedParams_AMemberOfAFreeFormObject_IsRefusedWhateverItHolds(t *testing.T) {
	route := memberNeedsRoute(edition.Free, edition.BuildCommunity)
	for _, value := range []any{true, false, nil, "", []any{}, float64(0)} {
		t.Run(fmt.Sprintf("%#v", value), func(t *testing.T) {
			params := map[string]any{"settings": map[string]any{"Maintenance_Mode": value, "signup_enabled": value}}
			if got, want := TierPrunedParams(route, params), []string{"settings.maintenance_mode"}; !slices.Equal(got, want) {
				t.Errorf("TierPrunedParams() = %v, want %v", got, want)
			}
		})
	}
}

// TestDropEmptyTierPruned_AMemberOfAFreeFormObject_IsLeftInTheCall verifies that
// a declared member that holds nothing is not taken out as an empty paid field
// is: the handler would send its null, so the call is refused over it, and must
// not run as if the caller had not named it.
func TestDropEmptyTierPruned_AMemberOfAFreeFormObject_IsLeftInTheCall(t *testing.T) {
	route := memberNeedsRoute(edition.Free, edition.BuildCommunity)
	for _, value := range []any{nil, "", []any{}} {
		t.Run(fmt.Sprintf("%#v", value), func(t *testing.T) {
			params := map[string]any{"settings": map[string]any{"maintenance_mode": value}}
			if DropEmptyTierPruned(route, params) || !reflect.DeepEqual(params, map[string]any{"settings": map[string]any{"maintenance_mode": value}}) {
				t.Errorf("DropEmptyTierPruned() left %v, want the call as it was sent", params)
			}
		})
	}
}

// valueNeedsInput is an input with closed lists whose values not every instance
// has: a text, a number, a list of either kind of the values and members of an
// object and of a list's entries.
type valueNeedsInput struct {
	Sort  string `json:"sort,omitempty"`
	Level int    `json:"level,omitempty"`
	Types []int  `json:"types,omitempty"`
	Link  struct {
		Kind string `json:"kind,omitempty"`
	} `json:"link"`
	Rules []struct {
		Level int `json:"level,omitempty"`
	} `json:"rules,omitempty"`
}

// TestTierPrunedParams_AValueOfAParam_IsRefusedAndItsNeighborIsNot verifies that
// one value of a param an instance does not have is found wherever the call
// gives it, at the root, in a list, below an object and in a list's entries, in
// any case and as a number however JSON decoded it, that the param with another
// value or with none is let through, and that the empty one stays in the call.
func TestTierPrunedParams_AValueOfAParam_IsRefusedAndItsNeighborIsNot(t *testing.T) {
	route := RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ valueNeedsInput) (testOutput, error) {
		return testOutput{}, nil
	}).WithMemberNeeds(ValueNeeds("sort", map[string]string{"WEIGHT.ASC": "premium", "HEALTH": "ultimate"})).
		WithMemberNeeds(ValueNeeds("types[]", map[string]string{"7": "premium"})).
		WithMemberNeeds(map[string]string{"level=5": "premium", "link.kind=BLOCKS": "premium", "rules[].level=60": NeedsEnterpriseBuild})
	route.TierPruned = TierPrunedInput(route, edition.Free, edition.BuildCommunity)
	if len(route.TierPruned) != 6 {
		t.Fatalf("TierPruned = %v, want the six values", route.TierPruned)
	}
	if roots := TierPrunedRoots(route); !slices.Equal(roots, []string{"level", "link", "rules", "sort", "types"}) {
		t.Errorf("TierPrunedRoots() = %v, want the params the values are of", roots)
	}
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   []string
	}{
		{"another value of each", map[string]any{
			"sort": "TITLE", "level": 50, "types": []any{17}, "link": map[string]any{"kind": "RELATED"}, "rules": []any{map[string]any{"level": 6}},
		}, nil},
		{"nothing in each", map[string]any{"sort": "", "level": nil, "types": []any{}, "link": map[string]any{"kind": ""}, "rules": nil}, nil},
		{"a text with a period, in another case", map[string]any{"Sort": "weight.asc"}, []string{"sort=WEIGHT.ASC"}},
		{"a text with spaces a handler trims", map[string]any{"sort": " WEIGHT.ASC\t"}, []string{"sort=WEIGHT.ASC"}},
		{"a number JSON decoded", map[string]any{"level": float64(5)}, []string{"level=5"}},
		{"a number in a list, and alone for one", map[string]any{"types": []any{1, 7}}, []string{"types[1]=7"}},
		{"below an object", map[string]any{"link": map[string]any{"KIND": "blocks"}}, []string{"link.kind=BLOCKS"}},
		{"in the entries of a list", map[string]any{"rules": []any{map[string]any{"level": 30}, map[string]any{"level": 60}}}, []string{"rules[1].level=60"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedParams(route, tc.params); !slices.Equal(got, tc.want) {
				t.Errorf("TierPrunedParams(%v) = %v, want %v", tc.params, got, tc.want)
			}
			if DropEmptyTierPruned(route, tc.params) {
				t.Errorf("DropEmptyTierPruned() took something out of the call, now %v", tc.params)
			}
		})
	}
}

// TestTierPrunedParamsRefusal_AValue_IsNamedAndAnotherOneAskedFor verifies that
// the refusal names the value with the param and what it needs, and that it ends
// asking for another value, since an action may require the param: the call
// without it is advised only where a whole param, or one entry of a list, is
// what the instance lacks.
func TestTierPrunedParamsRefusal_AValue_IsNamedAndAnotherOneAskedFor(t *testing.T) {
	const another, without = "Send a value the action's schema lists to run the action at this tier.", "Send the call without "
	route := ActionRoute{TierPruned: map[string]string{
		"sort=WEIGHT_ASC": "premium", "level=5": "premium", "types[]=EPIC": "premium", "weight": "premium",
	}}
	for _, tc := range []struct {
		name   string
		pruned []string
		opens  string
		ends   string
	}{
		{"one value", []string{"sort=WEIGHT_ASC"}, `demo/list: param "sort=WEIGHT_ASC" needs GitLab Premium or Ultimate, and `, another},
		{"two values", []string{"level=5", "sort=WEIGHT_ASC"}, `demo/list: param "level=5" needs GitLab Premium or Ultimate and `, another},
		{"an entry of a list", []string{"types[0]=EPIC"}, `demo/list: param "types[0]=EPIC" needs GitLab Premium or Ultimate, and `, without + "it to run the action at this tier."},
		{"a value beside a whole param", []string{"sort=WEIGHT_ASC", "weight"}, `demo/list: param "sort=WEIGHT_ASC" needs `, without + "them to run the action at this tier."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := TierPrunedParamsRefusal("demo/list", route, tc.pruned, edition.Served{Build: edition.BuildEnterprise}, true).Content[0].(*mcp.TextContent).Text
			if !strings.HasPrefix(text, tc.opens) || !strings.HasSuffix(text, tc.ends) {
				t.Errorf("TierPrunedParamsRefusal() = %q, want it to open with %q and end with %q", text, tc.opens, tc.ends)
			}
		})
	}
}

// TestSpelledValue_ANumberIsWrittenInDigits verifies that a value of a closed
// list is spelled one way whatever decoded it, since the paths that name one are
// compared with the enum Go built and with the one JSON decoded.
func TestSpelledValue_ANumberIsWrittenInDigits(t *testing.T) {
	for _, tc := range []struct {
		value any
		want  string
	}{{"BLOCKS", "BLOCKS"}, {5, "5"}, {float64(5), "5"}, {float64(10000000), "10000000"}, {1.5, "1.5"}, {json.Number("60"), "60"}, {nil, "<nil>"}} {
		t.Run(tc.want, func(t *testing.T) {
			if got := SpelledValue(tc.value); got != tc.want {
				t.Errorf("SpelledValue(%#v) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

// listNeedsInput is an input with a list whose values not every instance has,
// beside a number a call can give so that its params do not decode.
type listNeedsInput struct {
	Fields []string `json:"fields,omitempty"`
	Limit  int      `json:"limit,omitempty"`
}

// TestTierPrunedParams_AValueOfAList_IsRefusedAndItsNeighborIsNot verifies that
// a value of a list an instance does not have is found where the call gives it,
// in a list and alone, also in a call the decoder refuses over another param,
// and that the list itself and its other values are let through.
func TestTierPrunedParams_AValueOfAList_IsRefusedAndItsNeighborIsNot(t *testing.T) {
	route := RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ listNeedsInput) (testOutput, error) {
		return testOutput{}, nil
	}).WithMemberNeeds(map[string]string{ListValuePath("fields", "weight"): "premium", ListValuePath("fields", "health"): "ultimate"})
	route.TierPruned = TierPrunedInput(route, edition.Free, edition.BuildEnterprise)
	if want := map[string]string{"fields[]=weight": "premium", "fields[]=health": "ultimate"}; !reflect.DeepEqual(route.TierPruned, want) {
		t.Fatalf("TierPruned = %v, want %v", route.TierPruned, want)
	}
	if roots := TierPrunedRoots(route); !slices.Equal(roots, []string{"fields"}) {
		t.Errorf("TierPrunedRoots() = %v, want the list", roots)
	}
	for _, tc := range []struct {
		name   string
		params map[string]any
		want   []string
	}{
		{"no list", map[string]any{"other": []any{"weight"}}, nil},
		{"another value", map[string]any{"fields": []any{"title"}}, nil},
		{"both beside another", map[string]any{"fields": []any{"title", "weight", "health"}}, []string{"fields[1]=weight", "fields[2]=health"}},
		{"in any case of the param", map[string]any{"Fields": []any{"weight"}}, []string{"fields[0]=weight"}},
		{"alone", map[string]any{"fields": "weight"}, []string{"fields[0]=weight"}},
		{"alone beside a param that does not decode", map[string]any{"fields": "weight", "limit": "many"}, []string{"fields[0]=weight"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := TierPrunedParams(route, tc.params); !slices.Equal(got, tc.want) {
				t.Errorf("TierPrunedParams(%v) = %v, want %v", tc.params, got, tc.want)
			}
		})
	}
}
