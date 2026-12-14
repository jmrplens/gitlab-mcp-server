// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"fmt"
	"maps"
	"slices"
	"sort"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
)

// The type grain reads what a type models from a converter pairing it with a
// client-go struct, or from the client-go methods a handler builds it out of
// (a projection). A handler can fill a type through neither: it decodes
// GitLab's answer into a client-go struct with a request of its own, because
// client-go has no method for the route, and converts it through a shared
// shape's converter, or it fills another tools package's type through that
// package's converter. Such a type had no pairing here, was skipped as a
// response nothing held, and left every field of the shape it is declared as
// unjudged rather than not sent, since the structs scope judges the shape at
// every site and a site nothing held could be the one that sends a field
// (issue 2021): the work item and vulnerability notes are toolutil's note
// shapes, decoded into gl.Note off routes client-go does not model, and a
// user's contribution events are the events package's row.
//
// requestedPairings says, type by type, which client-go struct the handler
// decodes the answer into and which routes it asks for it: client-go methods
// where client-go has them, and the routes the handler builds itself where it
// has none, spelled as the record mounts them. The type grain judges the type
// against exactly those routes, the way it judges a projection against its
// methods, and lists it in [TypedShapeCheck.Requested].
//
// [requestedPairingProblems] holds each entry to the tree: a type the package
// no longer publishes or that a converter or projection now pairs, a method
// client-go has no route for, a route the record does not mount or a request
// client-go now has a method for is a stale declaration.

// requestedPairing names the routes one output type is filled from when no
// converter or projection pairs it.
type requestedPairing struct {
	// Package is the internal/tools domain name, and Type the output type's
	// name in it.
	Package string
	Type    string
	// SDKType is the client-go struct the handler decodes the answer into,
	// by its bare name, which is what a finding names and what the unsurfaced
	// direction asks whether client-go models a key of.
	SDKType string
	// Methods are the client-go methods, "Service.Method", the handler calls.
	Methods []string
	// Requests are the routes the handler asks for itself, through a request
	// of its own, for want of a client-go method.
	Requests []requestedRoute
	// Reason says where the handler fills the type, for a reviewer to hold
	// the entry to.
	Reason string
}

// requestedRoute is one route a handler asks for with a request of its own.
type requestedRoute struct {
	// Method is the HTTP verb, uppercase, and Path the route as the record
	// mounts it, without the /api/:version prefix.
	Method string
	Path   string
	// Many is true for a route answering with a list of the struct.
	Many bool
}

// key names the route among the methods a projection reaches, which is where
// [describedProjections] looks a method's routes up. It cannot meet a
// client-go method's name, which never holds a space.
func (r requestedRoute) key() string {
	return requestPrefix + r.Method + " " + r.Path
}

// requestPrefix opens the key of a route a handler requests itself.
const requestPrefix = "request "

// sdkRoute is the route in the spelling the type grain reads client-go's in.
func (r requestedRoute) sdkRoute() sdkRoute {
	return sdkRoute{Method: r.Method, Path: pathShape(r.Path), Many: r.Many}
}

// noteRoutes are the four routes a note collection is read, created, read
// one by one and edited at, under the collection path the record mounts.
func noteRoutes(collection string) []requestedRoute {
	return []requestedRoute{
		{Method: "GET", Path: collection, Many: true},
		{Method: "POST", Path: collection},
		{Method: "GET", Path: collection + "/:note_id"},
		{Method: "PUT", Path: collection + "/:note_id"},
	}
}

// Where each handler fills its type, cited once per package.
const (
	reasonWorkItemNotes = "internal/tools/workitemnotes decodes the answer of each route into gl.Note with a request of " +
		"its own (listNotes and doNote, through client.GL().NewRequest), since client-go has no method for the work item " +
		"notes routes, and converts it with toolutil.NoteOutputFromGitLab; the project routes fill NoteOutput and the " +
		"namespace routes NamespaceNoteOutput"
	reasonWorkItemThreadNotes = "internal/tools/workitemdiscussions decodes the answer of each route into gl.Note with a " +
		"request of its own (listNotes and doNote, through client.GL().NewRequest), since client-go has no method for the " +
		"work item thread notes routes, and converts it with toolutil.DiscussionThreadNoteOutputFromGitLab; the project " +
		"routes fill NoteOutput and the namespace routes NamespaceNoteOutput"
	reasonVulnerabilityNotes = "internal/tools/vulnerabilities decodes the answer of each route into gl.Note with a " +
		"request of its own (ListNotes and doNote, through client.GL().NewRequest), since client-go has no method for the " +
		"vulnerability notes routes, and converts it with toolutil.NoteOutputFromGitLab"
	reasonUserContributionEvents = "internal/tools/users answers user.contribution_events with " +
		"Users.ListUserContributionEvents and converts each event with events.ToContributionEventOutput, the events " +
		"package's converter, into the events package's row, which ContributionEventOutput is declared as"
)

// requestedPairings is every output type the type grain judges through the
// routes its handler requests.
var requestedPairings = []requestedPairing{
	{
		Package: "workitemnotes", Type: "NoteOutput", SDKType: "Note",
		Requests: noteRoutes("/projects/:id/-/work_items/:work_item_iid/notes"), Reason: reasonWorkItemNotes,
	},
	{
		Package: "workitemnotes", Type: "NamespaceNoteOutput", SDKType: "Note",
		Requests: noteRoutes("/namespaces/:id/-/work_items/:work_item_iid/notes"), Reason: reasonWorkItemNotes,
	},
	{
		Package: "workitemdiscussions", Type: "NoteOutput", SDKType: "Note",
		Requests: noteRoutes("/projects/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes"), Reason: reasonWorkItemThreadNotes,
	},
	{
		Package: "workitemdiscussions", Type: "NamespaceNoteOutput", SDKType: "Note",
		Requests: noteRoutes("/namespaces/:id/-/work_items/:work_item_iid/discussions/:discussion_id/notes"), Reason: reasonWorkItemThreadNotes,
	},
	{
		Package: "vulnerabilities", Type: "NoteOutput", SDKType: "Note",
		Requests: noteRoutes("/projects/:id/vulnerabilities/:noteable_id/notes"), Reason: reasonVulnerabilityNotes,
	},
	{
		Package: "users", Type: "ContributionEventOutput", SDKType: "ContributionEvent",
		Methods: []string{"Users.ListUserContributionEvents"}, Reason: reasonUserContributionEvents,
	},
}

// withRequested adds every requested pairing to the projections a type is
// judged through, in the shape a projection has: the client-go methods and
// the keys of the requested routes, whose routes [requestedMethodRoutes]
// supplies. A type a converter or a projection pairs keeps that pairing, and
// the entry is reported stale instead. It returns the keys of the types it
// paired, which is what [TypedShapeCheck.Requested] lists.
func withRequested(projected map[[2]string][]structs.ProjectionPairing, sdkTypes map[[2]string][]string) map[[2]string]bool {
	paired := map[[2]string]bool{}
	for _, pairing := range requestedPairings {
		key := [2]string{pairing.Package, pairing.Type}
		if len(sdkTypes[key]) > 0 || len(projected[key]) > 0 {
			continue
		}
		methods := slices.Clone(pairing.Methods)
		for _, route := range pairing.Requests {
			methods = append(methods, route.key())
		}
		projected[key] = []structs.ProjectionPairing{{Package: pairing.Package, MCPType: pairing.Type, SDKType: pairing.SDKType, Methods: methods}}
		paired[key] = true
	}
	return paired
}

// requestedMethodRoutes returns client-go's routes per method with the route
// of every requested route under its key, for the projection pass alone. The
// map client-go's routes came in is not written into, since the declaration
// checks read it as what client-go reaches.
func requestedMethodRoutes(methodRoutes map[string][]sdkRoute) map[string][]sdkRoute {
	out := maps.Clone(methodRoutes)
	if out == nil {
		out = map[string][]sdkRoute{}
	}
	for _, pairing := range requestedPairings {
		for _, route := range pairing.Requests {
			out[route.key()] = []sdkRoute{route.sdkRoute()}
		}
	}
	return out
}

// requestedPairingProblems is what no longer holds of the requested pairings:
// a type the package no longer publishes, one a converter or a projection now
// pairs, a client-go struct no converter models, a method client-go has no
// route for, a requested route the record does not mount, and one a client-go
// method now reaches. Each problem is a sentence, and the list is sorted.
func requestedPairingProblems(pairings []requestedPairing, join typeJoin, published []publishedType) []string {
	publishedNames := make(map[[2]string]bool, len(published))
	for _, candidate := range published {
		publishedNames[[2]string{shortPackage(candidate.Package), candidate.Name}] = true
	}
	reached := map[string]bool{}
	for _, routes := range join.methodRoutes {
		for _, route := range routes {
			reached[route.Method+" "+route.Path] = true
		}
	}
	var problems []string
	for _, pairing := range pairings {
		key := [2]string{pairing.Package, pairing.Type}
		prefix := "requested pairing " + pairing.Package + "." + pairing.Type
		if !publishedNames[key] {
			problems = append(problems, prefix+" names a type the package no longer publishes")
		}
		if len(join.sdkTypes[key]) > 0 {
			problems = append(problems, prefix+" names a type a converter pairs now")
		}
		if projections := join.projected[key]; len(projections) > 0 && !join.requested[key] {
			problems = append(problems, prefix+" names a type a projection pairs now")
		}
		if join.sdkFields[pairing.SDKType] == nil {
			problems = append(problems, fmt.Sprintf("%s names %s, which no converter pairs an output type with", prefix, pairing.SDKType))
		}
		for _, method := range pairing.Methods {
			if len(join.methodRoutes[method]) == 0 {
				problems = append(problems, fmt.Sprintf("%s names %s, which client-go has no route for", prefix, method))
			}
		}
		for _, route := range pairing.Requests {
			problems = append(problems, requestedRouteProblems(prefix, route, reached, join.index)...)
		}
	}
	sort.Strings(problems)
	return slices.Compact(problems)
}

// requestedRouteProblems is what no longer holds of one requested route.
func requestedRouteProblems(prefix string, route requestedRoute, reached map[string]bool, index *operationIndex) []string {
	spelled := route.Method + " " + route.Path
	shaped := route.sdkRoute()
	var problems []string
	if reached[shaped.Method+" "+shaped.Path] {
		problems = append(problems, fmt.Sprintf("%s requests %s, which a client-go method reaches now", prefix, spelled))
	}
	if _, quality, _ := index.lookup(route.Method, shaped.Path); quality != matchExact {
		problems = append(problems, fmt.Sprintf("%s requests %s, which the record does not mount", prefix, spelled))
	}
	return problems
}
