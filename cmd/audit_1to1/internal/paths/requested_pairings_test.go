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

// workItemNotes is the collection path the fixture's raw note routes hang
// off, as the record mounts it.
const workItemNotes = "/projects/:id/-/work_items/:work_item_iid/notes"

// notesRecord is a record holding the work item note routes, which client-go
// has no method for, the issue note routes it does, and a route mounted with
// no response, each annotated the way GitLab annotates them.
func notesRecord() apilive.Document {
	return apilive.Document{
		SchemaVersion: apilive.SchemaVersion,
		Entities: map[string]apilive.Entity{
			noteEntity: {Fields: []apilive.Field{{Name: "attachment"}, {Name: "body"}, {Name: "id"}}},
		},
		Routes: []apilive.Route{
			{Method: "GET", Path: apilive.EndpointPrefix + workItemNotes, Entity: noteEntity},
			{Method: "POST", Path: apilive.EndpointPrefix + workItemNotes, Entity: noteEntity},
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/issues/:noteable_id/notes", Entity: noteEntity},
			{Method: "GET", Path: apilive.EndpointPrefix + "/projects/:id/silent"},
		},
	}
}

// stubRequestedPairings replaces the declaration table for one test.
func stubRequestedPairings(t *testing.T, pairings []requestedPairing) {
	t.Helper()
	previous := requestedPairings
	requestedPairings = pairings
	t.Cleanup(func() { requestedPairings = previous })
}

// workItemNotesPairing is a requested pairing of the fixture's note type with
// the two raw routes the record mounts.
func workItemNotesPairing() requestedPairing {
	return requestedPairing{
		Package: "workitemnotes", Type: "NoteOutput", SDKType: "Note",
		Requests: []requestedRoute{{Method: "GET", Path: workItemNotes, Many: true}, {Method: "POST", Path: workItemNotes}},
		Reason:   "the planted pairing",
	}
}

// TestTypedShapeCheck_ARequestedType_IsHeldToTheRoutesItsHandlerAsksFor
// verifies what a requested pairing buys the type grain (issue 2021). The
// work item notes are decoded into gl.Note by a request of the handler's
// own, so no converter pairs the type and no projection names a method: the
// type was skipped, and every field of the shared note shape it is declared
// as stayed unjudged. Paired with the routes its handler requests, the type
// is compared against them, listed apart, and both directions are reported.
// A type whose pairing names a client-go method is held to that method's
// routes the same way.
func TestTypedShapeCheck_ARequestedType_IsHeldToTheRoutesItsHandlerAsksFor(t *testing.T) {
	stubTypeGrainInputs(t, structs.Pairings{ClientGoDir: "/client-go"}, nil, nil)
	stubMethodRoutes(t, map[string][]sdkRoute{"Notes.ListIssueNotes": {{Method: "GET", Path: "/projects/:/issues/:/notes", Many: true}}})
	stubRequestedPairings(t, []requestedPairing{
		workItemNotesPairing(),
		{Package: "issuenotes", Type: "NoteOutput", SDKType: "Note", Methods: []string{"Notes.ListIssueNotes"}, Reason: "the planted pairing"},
	})
	doc := notesRecord()

	check := typedShapeCheck("", newOperationIndex(doc), newConditionIndex(doc), []publishedType{
		{Package: "internal/tools/workitemnotes", Name: "NoteOutput", Fields: []string{"body", "id", "phantom"}},
		{Package: "internal/tools/issuenotes", Name: "NoteOutput", Fields: []string{"attachment", "body", "id"}},
	})

	if check.Compared != 2 || check.SkippedNoPairing != 0 {
		t.Fatalf("check = %+v, want both types compared and none skipped", check)
	}
	if want := []string{"issuenotes.NoteOutput", "workitemnotes.NoteOutput"}; !slices.Equal(check.Requested, want) || len(check.Projections) != 0 {
		t.Errorf("requested = %v, projections = %v; want %v listed apart", check.Requested, check.Projections, want)
	}
	if len(check.Unpublished) != 1 || check.Unpublished[0].Field != "phantom" || check.Unpublished[0].Type != "NoteOutput" {
		t.Errorf("unpublished = %+v, want phantom on the work item note", check.Unpublished)
	}
	if len(check.Unsurfaced) != 1 || check.Unsurfaced[0].Field != "attachment" || check.Unsurfaced[0].Entity != noteEntity {
		t.Errorf("unsurfaced = %+v, want attachment, read on %s", check.Unsurfaced, noteEntity)
	}
}

// TestWithRequested_ATypeAConverterOrAProjectionPairs_KeepsItsPairing
// verifies that a requested pairing fills only the gap it is declared for: a
// type a converter or a projection pairs is judged through that pairing, and
// only a type nothing pairs is given the requested routes, under keys
// [requestedMethodRoutes] resolves and no client-go method can spell.
func TestWithRequested_ATypeAConverterOrAProjectionPairs_KeepsItsPairing(t *testing.T) {
	stubRequestedPairings(t, []requestedPairing{
		workItemNotesPairing(),
		{Package: "workitemnotes", Type: "ConvertedOutput", SDKType: "Note", Methods: []string{"Notes.ListIssueNotes"}},
		{Package: "workitemnotes", Type: "ProjectedOutput", SDKType: "Note", Methods: []string{"Notes.ListIssueNotes"}},
	})
	projection := []structs.ProjectionPairing{{Package: "workitemnotes", MCPType: "ProjectedOutput", SDKType: "Note", Methods: []string{"Notes.GetIssueNote"}}}
	projected := map[[2]string][]structs.ProjectionPairing{{"workitemnotes", "ProjectedOutput"}: projection}

	paired := withRequested(projected, map[[2]string][]string{{"workitemnotes", "ConvertedOutput"}: {"Note"}})

	if want := map[[2]string]bool{{"workitemnotes", "NoteOutput"}: true}; len(paired) != 1 || !paired[[2]string{"workitemnotes", "NoteOutput"}] {
		t.Errorf("paired = %v, want %v", paired, want)
	}
	if _, ok := projected[[2]string{"workitemnotes", "ConvertedOutput"}]; ok {
		t.Error("a type a converter pairs was given the requested routes")
	}
	if got := projected[[2]string{"workitemnotes", "ProjectedOutput"}]; !slices.Equal(got[0].Methods, projection[0].Methods) {
		t.Errorf("a projected type's methods became %v", got[0].Methods)
	}
	methods := projected[[2]string{"workitemnotes", "NoteOutput"}][0].Methods
	routes := requestedMethodRoutes(map[string][]sdkRoute{"Notes.ListIssueNotes": nil})
	for _, method := range methods {
		if !strings.HasPrefix(method, requestPrefix) || strings.Count(method, " ") < 2 || len(routes[method]) != 1 {
			t.Errorf("requested route key %q resolves to %v, want one route under a key no method spells", method, routes[method])
		}
	}
	if got := routes["request GET "+workItemNotes]; len(got) != 1 || got[0].Path != "/projects/:/-/work_items/:/notes" || !got[0].Many {
		t.Errorf("the requested GET resolves to %+v, want the collection in client-go's spelling", got)
	}
	if _, ok := routes["Notes.ListIssueNotes"]; !ok {
		t.Error("requestedMethodRoutes dropped a client-go method")
	}
}

// TestRequestedPairingProblems_WhatNoLongerDescribesTheTree_IsReported
// verifies the table is held to the tree like every declaration table here:
// a type the package no longer publishes, one a converter or a projection
// pairs now, a client-go struct no converter models, a method client-go has
// no route for, a requested route the record does not mount and one a
// client-go method now reaches are each a stale declaration, which the
// type grain reports where the gate reads it.
func TestRequestedPairingProblems_WhatNoLongerDescribesTheTree_IsReported(t *testing.T) {
	pairings := []requestedPairing{
		workItemNotesPairing(),
		{Package: "workitemnotes", Type: "GoneOutput", SDKType: "Note", Requests: []requestedRoute{{Method: "GET", Path: workItemNotes}}},
		{Package: "workitemnotes", Type: "ConvertedOutput", SDKType: "Note", Methods: []string{"Notes.Gone"}},
		{Package: "workitemnotes", Type: "ProjectedOutput", SDKType: "Widget", Requests: []requestedRoute{{Method: "GET", Path: "/projects/:id/nowhere"}}},
		{Package: "issuenotes", Type: "NoteOutput", SDKType: "Note", Requests: []requestedRoute{{Method: "GET", Path: "/projects/:id/issues/:noteable_id/notes"}}},
	}
	published := []publishedType{
		{Package: "internal/tools/workitemnotes", Name: "NoteOutput"},
		{Package: "internal/tools/workitemnotes", Name: "ConvertedOutput"},
		{Package: "internal/tools/workitemnotes", Name: "ProjectedOutput"},
		{Package: "internal/tools/issuenotes", Name: "NoteOutput"},
	}
	join := typeJoin{
		index:        newOperationIndex(notesRecord()),
		methodRoutes: map[string][]sdkRoute{"Notes.ListIssueNotes": {{Method: "GET", Path: "/projects/:/issues/:/notes", Many: true}}},
		sdkTypes:     map[[2]string][]string{{"workitemnotes", "ConvertedOutput"}: {"Note"}},
		projected:    map[[2]string][]structs.ProjectionPairing{{"workitemnotes", "ProjectedOutput"}: {{SDKType: "Widget"}}},
		sdkFields:    map[string]map[string]bool{"Note": {"body": true}},
		requested:    map[[2]string]bool{{"workitemnotes", "NoteOutput"}: true},
	}

	got := requestedPairingProblems(pairings, join, published)

	want := []string{
		"requested pairing issuenotes.NoteOutput requests GET /projects/:id/issues/:noteable_id/notes, which a client-go method reaches now",
		"requested pairing workitemnotes.ConvertedOutput names Notes.Gone, which client-go has no route for",
		"requested pairing workitemnotes.ConvertedOutput names a type a converter pairs now",
		"requested pairing workitemnotes.GoneOutput names a type the package no longer publishes",
		"requested pairing workitemnotes.ProjectedOutput names Widget, which no converter pairs an output type with",
		"requested pairing workitemnotes.ProjectedOutput names a type a projection pairs now",
		"requested pairing workitemnotes.ProjectedOutput requests GET /projects/:id/nowhere, which the record does not mount",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRequestedPairings_EveryEntry_IsWellFormed holds the real table to what a
// reader of a row needs: the type, the client-go struct the answer is decoded
// into, at least one method or route, every route spelled as the record
// mounts it, and a reason, each type once.
func TestRequestedPairings_EveryEntry_IsWellFormed(t *testing.T) {
	seen := map[[2]string]bool{}
	for _, pairing := range requestedPairings {
		key := [2]string{pairing.Package, pairing.Type}
		if pairing.Package == "" || pairing.Type == "" || pairing.SDKType == "" || pairing.Reason == "" {
			t.Errorf("requested pairing %+v is missing its type, client-go struct or reason", pairing)
		}
		if len(pairing.Methods)+len(pairing.Requests) == 0 {
			t.Errorf("requested pairing %s.%s names neither a method nor a route", pairing.Package, pairing.Type)
		}
		for _, route := range pairing.Requests {
			if route.Method != strings.ToUpper(route.Method) || !strings.HasPrefix(route.Path, "/") || strings.Contains(route.Path, apilive.EndpointPrefix) {
				t.Errorf("requested pairing %s.%s requests %s %s, which is not a route as the record mounts it", pairing.Package, pairing.Type, route.Method, route.Path)
			}
		}
		if seen[key] {
			t.Errorf("requested pairing %s.%s is written twice", pairing.Package, pairing.Type)
		}
		seen[key] = true
	}
}
