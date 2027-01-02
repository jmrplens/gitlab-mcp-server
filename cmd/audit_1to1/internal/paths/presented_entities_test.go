// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// presentedRecord is a record holding the group routes the declarations are
// about the way GitLab mounts them: the GET annotated with the entity it
// renders, the restore and the cancel annotated with none, and a route of the
// same kind annotated with its own entity for a stale declaration to name.
func presentedRecord() apilive.Document {
	return apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Entities: map[string]apilive.Entity{
			groupDetailEntity: {Fields: []apilive.Field{{Name: "id"}, {Name: "name"}, {Name: "shared_runners_setting"}}},
		},
		Routes: []apilive.Route{
			{Method: "GET", Path: apilive.EndpointPrefix + "/groups/:id", Entity: groupDetailEntity},
			{Method: "POST", Path: apilive.EndpointPrefix + "/groups/:id/restore"},
			{Method: "POST", Path: apilive.EndpointPrefix + "/groups/:id/cancel"},
			{Method: "POST", Path: apilive.EndpointPrefix + "/groups/:id/archive", Entity: groupDetailEntity},
		},
	}
}

// stubPresentedEntities replaces the declaration table for one test.
func stubPresentedEntities(t *testing.T, declarations []presentedEntity) {
	t.Helper()
	previous := presentedEntities
	presentedEntities = declarations
	t.Cleanup(func() { presentedEntities = previous })
}

// groupPairing pairs the fixture's group output with gl.Group, whose methods
// reach the routes the test names.
var groupPairing = structs.Pairings{
	ClientGoDir: "/client-go",
	Outputs:     []structs.OutputPairing{{Package: "groups", MCPType: "DetailOutput", SDKType: "Group"}},
}

// TestTypedShapeCheck_ARouteTheRecordGivesNoEntity_IsSearchedAsTheOneItsHandlerPresents
// verifies what the presented entity declarations buy the type grain (issue
// 2021). GitLab's record annotates POST /groups/:id/restore with no entity, so
// the grain dropped it and a type filled from it was held against only its
// other routes, which left every field none of them sends unjudged. With the
// entity the handler presents, the route is searched like any other; a route
// declared to present no entity is searched too, sends none of a struct's
// keys, which is what its handler says, and is no longer dropped from the
// routes beside it. A type whose one route presents nothing has no response
// to be compared with and is skipped as before. The record's own annotation
// stands over a declaration that the handler presents none, and a route
// searched for one method is still dropped for another that names no entity,
// whose answer the first says nothing about.
func TestTypedShapeCheck_ARouteTheRecordGivesNoEntity_IsSearchedAsTheOneItsHandlerPresents(t *testing.T) {
	restore := sdkRoute{Method: "POST", Path: "/groups/:/restore"}
	cancel := sdkRoute{Method: "POST", Path: "/groups/:/cancel"}
	get := sdkRoute{Method: "GET", Path: "/groups/:"}
	presentsGroup := presentedEntity{Method: "POST", Path: "/groups/:id/restore", Entity: groupDetailEntity}
	presentsNothing := presentedEntity{Method: "POST", Path: "/groups/:id/cancel"}
	cases := []struct {
		name         string
		declarations []presentedEntity
		routes       []sdkRoute
		dropped      []string
		skipped      bool
		unpublished  []string
	}{
		{name: "a route no declaration reads, alone", routes: []sdkRoute{restore}, skipped: true},
		{name: "a route no declaration reads, beside another", routes: []sdkRoute{get, cancel}, dropped: []string{"POST /groups/:/cancel"}, unpublished: []string{"phantom"}},
		{name: "a route whose handler presents an entity", declarations: []presentedEntity{presentsGroup}, routes: []sdkRoute{restore}, unpublished: []string{"phantom"}},
		{name: "a route whose handler presents none, beside another", declarations: []presentedEntity{presentsNothing}, routes: []sdkRoute{get, cancel}, unpublished: []string{"phantom"}},
		{name: "a route whose handler presents none, alone", declarations: []presentedEntity{presentsNothing}, routes: []sdkRoute{cancel}, skipped: true},
		{
			name:         "a route the record annotates, declared to present none, answers with the record's entity",
			declarations: []presentedEntity{{Method: "POST", Path: "/groups/:id/archive"}},
			routes:       []sdkRoute{{Method: "POST", Path: "/groups/:/archive"}}, unpublished: []string{"phantom"},
		},
		{
			name:    "a route one method reaches with an entity and another without one stays dropped for the second",
			routes:  []sdkRoute{{Method: "POST", Path: "/groups/:/restore", Entity: groupDetailEntity}, restore},
			dropped: []string{"POST /groups/:/restore"}, unpublished: []string{"phantom"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stubTypeGrainInputs(t, groupPairing, nil, map[string][]sdkRoute{"Group": testCase.routes})
			stubPresentedEntities(t, testCase.declarations)
			doc := presentedRecord()
			published := []publishedType{{Package: "internal/tools/groups", Name: "DetailOutput", Fields: []string{"id", "name", "phantom"}}}

			check, sites := judgeTypes("", newOperationIndex(doc), newConditionIndex(doc), published)

			if testCase.skipped {
				if check.Compared != 0 || check.SkippedNoSchema != 1 {
					t.Errorf("check = %+v, want the type skipped for want of a response", check)
				}
				return
			}
			if check.Compared != 1 || len(sites) != 1 || !slices.Equal(sites[0].Dropped, testCase.dropped) {
				t.Fatalf("check = %+v, sites = %+v; want the type compared with %v dropped", check, sites, testCase.dropped)
			}
			var got []string
			for _, finding := range check.Unpublished {
				got = append(got, finding.Field)
			}
			slices.Sort(got)
			if !slices.Equal(got, testCase.unpublished) {
				t.Errorf("unpublished = %v, want %v", got, testCase.unpublished)
			}
		})
	}
}

// TestPresentedRoute_ReadsOnlyARouteWithNoEntityOfItsOwn verifies that a
// declaration adds an entity only where nothing else names one: a route a
// scope declaration already carried an entity onto keeps it, a route no
// declaration names is returned as it is, and only a declaration with no
// entity says the handler presents none.
func TestPresentedRoute_ReadsOnlyARouteWithNoEntityOfItsOwn(t *testing.T) {
	stubPresentedEntities(t, []presentedEntity{
		{Method: "POST", Path: "/groups/:id/restore", Entity: groupDetailEntity},
		{Method: "POST", Path: "/groups/:id/cancel"},
	})
	cases := []struct {
		name    string
		route   sdkRoute
		entity  string
		nothing bool
	}{
		{name: "a declared route", route: sdkRoute{Method: "POST", Path: "/groups/:/restore"}, entity: groupDetailEntity},
		{name: "a route declared to present none", route: sdkRoute{Method: "POST", Path: "/groups/:/cancel"}, nothing: true},
		{name: "a route that names its entity already", route: sdkRoute{Method: "POST", Path: "/groups/:/cancel", Entity: blobEntity}, entity: blobEntity},
		{name: "a route of another method", route: sdkRoute{Method: "GET", Path: "/groups/:/restore"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, nothing := presentedRoute(testCase.route)

			if got.Entity != testCase.entity || nothing != testCase.nothing {
				t.Errorf("presentedRoute() = (%+v, %t), want entity %q and %t", got, nothing, testCase.entity, testCase.nothing)
			}
		})
	}
}

// TestPresentedDeclarationProblems_WhatNoLongerDescribesTheTree_IsReported
// verifies the declarations are held to the record and to client-go like
// every declaration table here: a route no client-go method reaches, one the
// record does not mount, one the record now annotates itself, and an entity
// the record holds none of are each a stale declaration.
func TestPresentedDeclarationProblems_WhatNoLongerDescribesTheTree_IsReported(t *testing.T) {
	methodRoutes := map[string][]sdkRoute{
		"Groups.RestoreGroup": {{Method: "POST", Path: "/groups/:/restore"}},
		"Groups.CancelGroup":  {{Method: "POST", Path: "/groups/:/cancel"}},
		"Groups.ArchiveGroup": {{Method: "POST", Path: "/groups/:/archive"}},
		"Groups.GoneGroup":    {{Method: "POST", Path: "/groups/:/gone"}},
	}
	declarations := []presentedEntity{
		{Method: "POST", Path: "/groups/:id/restore", Entity: groupDetailEntity},
		{Method: "POST", Path: "/groups/:id/cancel"},
		{Method: "POST", Path: "/groups/:id/archive", Entity: groupDetailEntity},
		{Method: "POST", Path: "/groups/:id/gone", Entity: groupDetailEntity},
		{Method: "POST", Path: "/groups/:id/restore", Entity: "API::Entities::Missing"},
		{Method: "DELETE", Path: "/groups/:id/restore", Entity: groupDetailEntity},
	}

	got := presentedDeclarationProblems(declarations, methodRoutes, newOperationIndex(presentedRecord()))

	want := []string{
		"presented entity declaration DELETE /groups/:id/restore names a route no client-go method reaches",
		"presented entity declaration DELETE /groups/:id/restore names a route the record does not mount",
		"presented entity declaration POST /groups/:id/archive names a route the record now annotates with " + groupDetailEntity,
		"presented entity declaration POST /groups/:id/gone names a route the record does not mount",
		"presented entity declaration POST /groups/:id/restore names API::Entities::Missing, which the record holds no entity for",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// stubBesideEntities replaces the second entity table for one test.
func stubBesideEntities(t *testing.T, declarations []besideEntity) {
	t.Helper()
	previous := besideEntities
	besideEntities = declarations
	t.Cleanup(func() { besideEntities = previous })
}

// besideRecord is a record whose GET /groups/:id is annotated with the entity
// everybody is sent, while a second entity adds one key for an administrator.
func besideRecord() apilive.Document {
	record := presentedRecord()
	record.Entities["API::Entities::GroupForAdmins"] = apilive.Entity{Fields: []apilive.Field{{Name: "id"}, {Name: "name"}, {Name: "plan"}}}
	return record
}

// TestTypedShapeCheck_ARouteThatPresentsASecondEntity_IsSearchedAsBoth
// verifies what a second entity buys the type grain in both directions. Read
// by its annotation alone, the route hides the key only the second entity
// sends: a type without it is reported by nothing and a type with it is called
// unpublished. Read as both, the first is reported and the second is not, and
// a key both entities send keeps the annotated one as its source.
func TestTypedShapeCheck_ARouteThatPresentsASecondEntity_IsSearchedAsBoth(t *testing.T) {
	declared := []besideEntity{{Method: "GET", Path: "/groups/:id", Annotated: groupDetailEntity, Entity: "API::Entities::GroupForAdmins"}}
	cases := []struct {
		name         string
		declarations []besideEntity
		fields       []string
		unpublished  []string
		unsurfaced   []string
	}{
		{name: "undeclared, and the type lacks the key", fields: []string{"id", "name"}, unsurfaced: []string{"shared_runners_setting"}},
		{name: "undeclared, and the type has the key", fields: []string{"id", "name", "plan"}, unpublished: []string{"plan"}, unsurfaced: []string{"shared_runners_setting"}},
		{name: "declared, and the type lacks the key", declarations: declared, fields: []string{"id", "name"}, unsurfaced: []string{"plan", "shared_runners_setting"}},
		{name: "declared, and the type has the key", declarations: declared, fields: []string{"id", "name", "plan"}, unsurfaced: []string{"shared_runners_setting"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stubTypeGrainInputs(t, groupPairing, nil, map[string][]sdkRoute{"Group": {{Method: "GET", Path: "/groups/:"}}})
			stubBesideEntities(t, testCase.declarations)
			doc := besideRecord()
			published := []publishedType{{Package: "internal/tools/groups", Name: "DetailOutput", Fields: testCase.fields}}

			check, _ := judgeTypes("", newOperationIndex(doc), newConditionIndex(doc), published)

			var unpublished, unsurfaced []string
			for _, finding := range check.Unpublished {
				unpublished = append(unpublished, finding.Field)
			}
			for _, finding := range check.Unsurfaced {
				unsurfaced = append(unsurfaced, finding.Field)
				if finding.Field == "shared_runners_setting" && finding.Entity != groupDetailEntity {
					t.Errorf("%s is credited to %s, want the annotated entity", finding.Field, finding.Entity)
				}
			}
			slices.Sort(unsurfaced)
			if !slices.Equal(unpublished, testCase.unpublished) || !slices.Equal(unsurfaced, testCase.unsurfaced) {
				t.Errorf("unpublished = %v, unsurfaced = %v; want %v and %v", unpublished, unsurfaced, testCase.unpublished, testCase.unsurfaced)
			}
		})
	}
}

// TestBesideDeclarationProblems_WhatNoLongerDescribesTheTree_IsReported
// verifies a second entity is held to the record and to client-go: a route no
// client-go method reaches, one the record does not mount, one annotated with
// another entity than the row says, and a second entity that adds no key are
// each a stale declaration.
func TestBesideDeclarationProblems_WhatNoLongerDescribesTheTree_IsReported(t *testing.T) {
	methodRoutes := map[string][]sdkRoute{
		"Groups.GetGroup":     {{Method: "GET", Path: "/groups/:"}},
		"Groups.ArchiveGroup": {{Method: "POST", Path: "/groups/:/archive"}},
		"Groups.GoneGroup":    {{Method: "POST", Path: "/groups/:/gone"}},
	}
	const admins = "API::Entities::GroupForAdmins"
	declarations := []besideEntity{
		{Method: "GET", Path: "/groups/:id", Annotated: groupDetailEntity, Entity: admins},
		{Method: "POST", Path: "/groups/:id/archive", Annotated: groupDetailEntity, Entity: groupDetailEntity},
		{Method: "GET", Path: "/groups/:id", Annotated: blobEntity, Entity: admins},
		{Method: "POST", Path: "/groups/:id/gone", Annotated: groupDetailEntity, Entity: admins},
		{Method: "POST", Path: "/groups/:id/restore", Entity: admins},
	}

	got := besideDeclarationProblems(declarations, methodRoutes, newOperationIndex(besideRecord()))

	want := []string{
		"second entity declaration GET /groups/:id says the record annotates it with " + blobEntity + `, and it does with "` + groupDetailEntity + `"`,
		"second entity declaration POST /groups/:id/archive names " + groupDetailEntity + ", which adds no key to the annotated entity",
		"second entity declaration POST /groups/:id/gone names a route the record does not mount",
		"second entity declaration POST /groups/:id/restore names a route no client-go method reaches",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestBesideEntities_EveryEntry_IsWellFormed holds the real table to what a
// reader of a row needs: a method, a path as the record spells it, both
// entities by the record's names, and a reason naming GitLab's handler, each
// route once.
func TestBesideEntities_EveryEntry_IsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, declaration := range besideEntities {
		key := declaration.Method + " " + declaration.Path
		if declaration.Method == "" || !strings.HasPrefix(declaration.Path, "/") || !strings.Contains(declaration.Reason, "lib/api/") {
			t.Errorf("second entity declaration %+v is missing its method, path or the handler its reason cites", declaration)
		}
		if !strings.HasPrefix(declaration.Annotated, "API::Entities::") || !strings.HasPrefix(declaration.Entity, "API::Entities::") {
			t.Errorf("second entity declaration %s names %q and %q, and the record names an entity as API::Entities::", key, declaration.Annotated, declaration.Entity)
		}
		if seen[key] {
			t.Errorf("second entity declaration %s is written twice", key)
		}
		seen[key] = true
	}
}

// TestPresentedEntities_EveryEntry_IsWellFormed holds the real table to what
// a reader of a row needs: a method, a path as the record spells it, a reason
// naming where GitLab's handler presents what it presents, and an entity, when
// there is one, by the record's name for it, each route once.
func TestPresentedEntities_EveryEntry_IsWellFormed(t *testing.T) {
	seen := map[string]bool{}
	for _, declaration := range presentedEntities {
		key := declaration.Method + " " + declaration.Path
		if declaration.Method == "" || !strings.HasPrefix(declaration.Path, "/") || !strings.Contains(declaration.Reason, "lib/api/") {
			t.Errorf("presented entity declaration %+v is missing its method, path or the handler its reason cites", declaration)
		}
		if declaration.Entity != "" && !strings.HasPrefix(declaration.Entity, "API::Entities::") {
			t.Errorf("presented entity declaration %s names %q, which is not how the record names an entity", key, declaration.Entity)
		}
		if seen[key] {
			t.Errorf("presented entity declaration %s is written twice", key)
		}
		seen[key] = true
	}
}
