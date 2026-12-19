// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"cmp"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
)

// ShapeCheck is what GitLab's own OpenAPI document says about the endpoints we
// were recorded calling.
//
// It answers a question no other rule in this repository can. The five original
// dimensions compare our types against client-go's, which models what the SDK
// carries rather than what GitLab serves; the endpoint comparison asks only
// whether a path exists. This asks what the answer at that path contains, from
// the document GitLab generates out of the code that renders it.
//
// What it says is an upper bound rather than an answer, because Grape renders a
// conditional expose (`expose :x, if: ->(_, options) { options[...] }`) only
// when the route passes the option, and the generator that writes the record
// cannot see the condition. A field in the record therefore proves that the
// entity can render it and nothing about a given route, so a decision about one
// endpoint's response is only settled by reading the entity's condition or a
// live answer. The epics domain published `subscribed` and `reference` on that
// mistake, both of them in the record and neither ever sent.
//
// It is asked at two grains, both reported and neither gating.
//
// [ShapeCheck.Unpublished] is the package grain: a package's recorded endpoints
// are unioned and every top-level output type of that package is held against
// the union. It is lossy in a way that can only produce a missing finding,
// never a false one (see [ShapeCheck.Join] and [unpublishedFields]), and it
// finds 610 fields across 130 packages, most of which are not phantoms. Three
// shapes dominate: our own wrappers around a JSON array, whose keys no endpoint
// can send because the document describes the element; our own answers to a 204
// and to a not-found; and an endpoint the document gives no schema for in a
// package where some other endpoint has one.
//
// [ShapeCheck.Typed] is the type grain, which cuts those away by asking only
// about the endpoints each type actually models. See [TypedShapeCheck].
type ShapeCheck struct {
	// Ran is false when the record could not be read, which is the only way
	// this check is skipped. Every other outcome is a finding or a pass.
	Ran bool `json:"ran"`
	// Record names the artifact that answered, so a reader of a finding knows
	// which GitLab it speaks for.
	Record string `json:"record,omitempty"`
	// Join says how many recorded endpoints could be looked up at all. It is
	// written even when every count is zero: a reader of a finding needs to
	// know how much of the inventory the comparison could see, and an absent
	// join reads as one that was not attempted.
	Join JoinQuality `json:"join"`
	// Untemplated are the literal path segments the inventory carries where
	// GitLab's document has a placeholder, most frequent first. Each is a
	// fixture value our own templating did not recognize as an identifier, so
	// this is a measure of the inventory's quality rather than a defect in the
	// server.
	Untemplated []UntemplatedSegment `json:"untemplated,omitempty"`
	// Unpublished are the output fields a package publishes that no endpoint it
	// was recorded calling declares in its response.
	Unpublished []UnpublishedField `json:"unpublished,omitempty"`
	// Typed is the same question asked at type grain, beside this one rather
	// than in place of it.
	Typed TypedShapeCheck `json:"typed"`
	// Sent is the reverse question: the fields GitLab's document says the
	// endpoints return that the package does not publish, each with what the
	// conditions record says about when GitLab sends it.
	Sent SentCheck `json:"sent"`
	// Orbit is both questions asked of the Orbit output types, whose routes
	// neither record above describes, against a recording of what GitLab.com
	// answered their handlers. See [OrbitCheck].
	Orbit OrbitCheck `json:"orbit"`
}

// JoinQuality is how much of the inventory could be compared at all.
type JoinQuality struct {
	// RESTRows is how many REST rows the inventory holds.
	RESTRows int `json:"rest_rows"`
	// Exact matched an operation with the placeholders spelled the same way.
	Exact int `json:"exact"`
	// Loose matched only after a literal segment of ours was accepted where
	// GitLab's document has a placeholder.
	Loose int `json:"loose"`
	// Across matched only through a segment of the route that holds what ours
	// spells: a splat, whose name no spelling of ours shares and which may hold
	// several segments, or a placeholder declared to take a slash.
	Across int `json:"across"`
	// Unmatched found no operation at all. GitLab's document covers 1847
	// operations and not every endpoint this server calls, so an unmatched row
	// is not by itself a finding.
	Unmatched int `json:"unmatched"`
}

// UntemplatedSegment is one literal path segment and how often it stood where
// an identifier belongs.
type UntemplatedSegment struct {
	Segment string `json:"segment"`
	Count   int    `json:"count"`
	Example string `json:"example"`
}

// UnpublishedField is one output field this server publishes that GitLab does
// not say it sends.
type UnpublishedField struct {
	// Grain is which join found it: "package" searched every endpoint the
	// owning package was recorded calling, "type" only the endpoints the type
	// itself models.
	Grain string `json:"grain"`
	// Package owns the type.
	Package string `json:"package"`
	// Type is the Go type publishing the field.
	Type string `json:"type"`
	// Field is the json tag.
	Field string `json:"field"`
	// Under is the response property this type sits under, set on a nested
	// finding only: at the top level a type is the response and sits under
	// nothing.
	Under string `json:"under,omitempty"`
	// SDKType is the client-go struct a converter fills the type from, which is
	// what named the operations searched. Type grain only.
	SDKType string `json:"sdk_type,omitempty"`
	// Endpoints is how many operations' responses were searched, counted the
	// same way at both grains: an operation the document leaves without a
	// response was not searched and is not among them. A field absent from
	// every one of them is a field a model is told to expect and will not
	// receive.
	Endpoints int `json:"endpoints_searched"`
	// Operations names those operations, in the collapsed spelling both sides
	// of the join meet in rather than as GitLab spells them. Type grain only:
	// at package grain there are up to thirty of them and the count is what a
	// reader wants.
	Operations []string `json:"operations,omitempty"`
	// Category and Reason are the declaration accounting for GitLab's document
	// not listing a field GitLab does send, and are empty for a finding nothing
	// accounts for. Type grain only: the package grain unions thirty responses
	// and cannot say which of them a field belongs to, so a declaration written
	// against it would excuse more than it read. See [shapeDeclaration].
	Category string `json:"category,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// declared reports whether a declaration accounts for this finding.
func (f UnpublishedField) declared() bool { return f.Category != "" }

// shapeCheck compares the recorded inventory with GitLab's OpenAPI record.
//
// The record is read from the repository rather than fetched, so this needs no
// network and runs wherever the rest of the scope runs.
func shapeCheck(root string, requests []requestinventory.Row, published []publishedType) ShapeCheck {
	record, err := apilive.Read(recordDir(root))
	if err != nil {
		return ShapeCheck{Ran: false}
	}

	index := newOperationIndex(record)
	check := ShapeCheck{Ran: true, Record: apilive.FileName}

	segments := map[string]*UntemplatedSegment{}
	byPackage := map[string]map[string]bool{}
	endpointsPerPackage := map[string]int{}
	sources := responseSources{}

	for _, request := range requests {
		if !strings.EqualFold(request.Kind, "rest") {
			continue
		}
		check.Join.RESTRows++

		operation, quality, literal := index.lookup(request.Method, request.Path)
		switch quality {
		case matchExact:
			check.Join.Exact++
		case matchLoose:
			check.Join.Loose++
			segment := segments[literal]
			if segment == nil {
				segment = &UntemplatedSegment{Segment: literal, Example: request.Path}
				segments[literal] = segment
			}
			segment.Count++
		case matchAcross:
			check.Join.Across++
		default:
			check.Join.Unmatched++
			continue
		}

		// An operation the document gives no response is nothing to search: it
		// names no field, so counting it would inflate the number a finding
		// reports as the responses it was held against.
		if len(operation.Response) == 0 {
			continue
		}

		endpointsPerPackage[request.Package]++
		fields := byPackage[request.Package]
		if fields == nil {
			fields = map[string]bool{}
			byPackage[request.Package] = fields
		}
		for _, name := range operation.Response {
			fields[name] = true
		}
		sources.note(request.Package, request.Method+" "+request.Path, operation.EntityOf, operation.Response)
	}

	check.Untemplated = sortedSegments(segments)
	check.Unpublished = unpublishedFields(published, byPackage, endpointsPerPackage)
	conditions := newConditionIndex(record)
	check.Typed = typedShapeCheck(root, index, conditions, published)
	check.Sent = sentCheck(conditions, sources, published)
	typed := &check.Typed
	check.Sent.Unsurfaced, typed.Unsurfaced, typed.NestedUnsurfaced, check.Sent.UnusedDeclarations = classifySentFindings(declaredUnsurfaced, check.Sent.Unsurfaced, typed.Unsurfaced, typed.NestedUnsurfaced)
	evidence := newOptionEvidence(conditions, index, requests)
	check.Sent.ContradictedDeclarations = evidence.contradictions(declaredUnsurfaced, check.Sent.Unsurfaced, slices.Concat(typed.Unsurfaced, typed.NestedUnsurfaced))
	return check
}

// sortedSegments orders the untemplated segments by how often each stood in for
// an identifier, so the one worth teaching the recorder about is first.
func sortedSegments(segments map[string]*UntemplatedSegment) []UntemplatedSegment {
	out := make([]UntemplatedSegment, 0, len(segments))
	for _, segment := range segments {
		out = append(out, *segment)
	}
	slices.SortFunc(out, func(a, b UntemplatedSegment) int {
		// The larger count first, then by name.
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Segment, b.Segment))
	})
	return out
}

// unpublishedFields reports every published field no endpoint of its package
// declares.
//
// The union over a package's endpoints is deliberately generous: a package
// calling twenty endpoints has twenty responses' worth of names, so a field
// only one of them sends still passes. That makes the check a lower bound,
// exact for a package with one endpoint and weaker as the package grows, and it
// is the honest shape available while the inventory records a package rather
// than an action. It cannot report a field GitLab does send, which is the
// property worth keeping.
func unpublishedFields(published []publishedType, byPackage map[string]map[string]bool, endpoints map[string]int) []UnpublishedField {
	var out []UnpublishedField
	for _, publishedType := range published {
		known := byPackage[publishedType.Package]
		if publishedType.Inner || len(known) == 0 {
			continue
		}
		for _, field := range publishedType.Fields {
			if known[field] {
				continue
			}
			out = append(out, UnpublishedField{
				Grain:     grainPackage,
				Package:   publishedType.Package,
				Type:      publishedType.Name,
				Field:     field,
				Endpoints: endpoints[publishedType.Package],
			})
		}
	}
	sortFindings(out)
	return out
}

// sortFindings orders the findings of either grain the way a reader reads them:
// down the tree, then by type, then by the property a nested type sits under,
// then by field.
//
// The property is part of the order because one nested type sits under several
// of them: a merge request's author, assignees and reviewers are all
// toolutil.BasicUserOutput, and the three findings on created_at would
// otherwise tie and come out in whatever order the sort left them.
//
// The client-go struct and the endpoints a finding was judged against close
// the order, for the same reason one step further: one nested type under one
// property of two types of a package is reported once for each, with the four
// keys above equal, and the sort keeps no input order, so two runs over one
// tree would put the pair either way round. Two findings equal on these as
// well were judged against the same responses, and nothing tells them apart.
func sortFindings(found []UnpublishedField) {
	slices.SortFunc(found, func(a, b UnpublishedField) int {
		return cmp.Or(strings.Compare(a.Package, b.Package), strings.Compare(a.Type, b.Type), strings.Compare(a.Under, b.Under), strings.Compare(a.Field, b.Field),
			strings.Compare(a.SDKType, b.SDKType), slices.Compare(a.Operations, b.Operations))
	})
}

// matchQuality says how an endpoint was looked up.
type matchQuality int

const (
	matchNone matchQuality = iota
	matchExact
	matchLoose
	matchAcross
)

// operation is one endpoint of the live record in the shape the joins here ask
// for: what GitLab answers it with, and the entity that answer renders.
//
// It is assembled rather than stored, because the record keeps the two apart:
// a route names an entity and the entity holds the fields, which is the edge a
// generated document flattens away. Assembling it here is what lets a nested
// comparison join on `expose :author, using: UserBasic` rather than on a
// property that happened to look like an object.
type operation struct {
	// Entity is the endpoint's `desc … success/entity` annotation, as the Ruby
	// name the record keys entities by. Empty for an endpoint annotated with
	// none, which is not a finding: 685 of 2110 routes render something the
	// annotation does not name.
	Entity string
	// Response is the keys the entity sends, sorted.
	Response []string
	// EntityOf names, per key, the entity that renders it.
	//
	// One entity per operation would be enough if an operation were one route,
	// and it is not: two routes collapse to one shape when their placeholders
	// differ only in name, and the shape's response is the union of theirs. A
	// union is not one entity's field list, so a key looked up on the entity
	// that happens to be first is answered with that entity's condition, which
	// is a wrong answer rather than a missing one.
	EntityOf map[string]string
	// Nested is, per field rendering an entity of its own, the keys that child
	// sends.
	Nested map[string][]string
	// NestedEntity names, per field Nested holds and per key under it, the
	// entity that renders the object, which is what a key GitLab sends inside
	// that object is read on for its conditions: a merge request's
	// head_pipeline is API::Entities::Ci::Pipeline. It is kept per key for the
	// reason EntityOf is one level up: where a shape merges two routes that
	// render one field with two entities, the union under the field is no one
	// entity's, and a key only the second sends would be read on the first,
	// which does not expose it. The first entity to render a key keeps it.
	NestedEntity map[string]map[string]string
	// Offset is true when the route declares both page and per_page, which is
	// GitLab's offset pagination: the answer carries X-Page, X-Next-Page,
	// X-Total and their siblings in the response headers.
	//
	// Pagination is the one thing about a response that is in no entity, so
	// nothing that compares published fields against the record can see it.
	// This is where the record does say: it carries the params each route
	// declares, and a route that takes per_page is a route whose answer is one
	// page of something longer. See [PaginationCheck].
	Offset bool
	// Keyset is true for a route whose code the record says reaches a keyset
	// paginator, which is GitLab's cursor pagination: the next page is asked
	// for with the cursor or page_token the Link header carries, and a
	// page/total block would be the wrong shape to publish for it. A route can
	// be both, since keyset is a caller's choice and offset GitLab's default.
	Keyset bool
	// Params is what the route declares it accepts, keyed by the name GitLab
	// spells, a nested one in subscripts under its parent. It is the half of
	// the record no comparison of published fields can use, and it answers the
	// one question about a request body that is not about names:
	// [AlwaysSentCheck] asks whether a param the SDK sends on every call is one
	// GitLab lets a caller leave out.
	//
	// Where two routes share a shape the params are unioned and a param either
	// declares required takes it, which is the direction that loses a finding
	// rather than inventing one.
	Params map[string]apilive.Param
	// Routes is how many mounted routes were folded into this operation, which
	// is one for an exact path and more for a shape two routes share. A reader
	// of Offset on a merged shape needs to know it is a union.
	Routes int
}

// operationIndex looks an endpoint up by method and path.
type operationIndex struct {
	// byPath is keyed on the path with placeholder names kept, which is the
	// exact match. Grape's placeholders are already spelled the way the
	// inventory records them, so this hits far more often than it did against
	// a generated document.
	byPath map[string]operation
	// byShape is keyed on the path with every placeholder collapsed to one
	// token, which is what lets our `:project_id` meet Grape's `:id`. Two
	// routes can share a shape, so the value is the union of their responses:
	// taking one arbitrarily would report the other's fields as unpublished.
	byShape map[string]operation
	// routes finds the route of a path a segment of the route holds more of
	// than one, which neither key above can spell.
	routes *apilive.RouteIndex
	// record is what the index was built from, kept for the entity a
	// declaration names for a route the record annotates with none
	// ([operationIndex.as]).
	record apilive.Document
}

// placeholder is the token every identifier segment collapses to when a path is
// reduced to its shape.
const placeholder = ":"

// newOperationIndex indexes every mounted route by the path a caller writes.
//
// A route with no entity annotation is indexed too, and deliberately: the join
// quality it reports is about whether this server's request reached an endpoint
// GitLab has, and dropping the unannotated ones would count a real endpoint as
// one GitLab does not serve. Whether there was an answer to search is a
// separate question, asked of the operation afterwards.
func newOperationIndex(record apilive.Document) *operationIndex {
	index := &operationIndex{
		byPath:  make(map[string]operation, len(record.Routes)),
		byShape: make(map[string]operation, len(record.Routes)),
		routes:  apilive.NewRouteIndex(record.Routes),
		record:  record,
	}
	for _, route := range record.Routes {
		// Every spelling Grape's optional groups allow is the route: the
		// scoped search is mounted as /groups/:id/(-/)search, and client-go
		// sends /groups/:id/-/search, which no lookup of the parenthesized
		// path could meet.
		for _, normalized := range apilive.ExpandOptional(apilive.NormalizePath(route.Path)) {
			index.add(record, route, normalized)
		}
	}
	return index
}

// add indexes one spelling of one route, under its exact path and its shape.
func (index *operationIndex) add(record apilive.Document, route apilive.Route, normalized string) {
	response := record.FieldNames(route.Entity)
	offset, keyset := routePagination(route)
	built := operation{
		Entity:       route.Entity,
		Response:     response,
		EntityOf:     entityOf(route.Entity, response),
		Nested:       record.NestedNames(route.Entity),
		NestedEntity: nestedEntityOf(record, route.Entity),
		Offset:       offset,
		Keyset:       keyset,
		Params:       route.Params,
		Routes:       1,
	}
	pathKey := route.Method + " " + normalized
	if taken, ok := index.byPath[pathKey]; !ok {
		index.byPath[pathKey] = built
	} else {
		// The record mounts a handful of routes twice, and the response of
		// the first is what this index answers with, as it always has. The
		// pagination facts are still merged in, because "some route at this
		// path paginates" is the claim a finding rests on and dropping the
		// second route's params would make it depend on mount order.
		taken.Offset = taken.Offset || offset
		taken.Keyset = taken.Keyset || keyset
		taken.Params = unionParams(taken.Params, route.Params)
		taken.Routes++
		index.byPath[pathKey] = taken
	}
	shapeKey := route.Method + " " + pathShape(normalized)
	merged := index.byShape[shapeKey]
	merged.Response = union(merged.Response, built.Response)
	merged.EntityOf = unionEntityOf(merged.EntityOf, built.EntityOf)
	merged.Nested = unionNested(merged.Nested, built.Nested)
	merged.NestedEntity = unionNestedEntityOf(merged.NestedEntity, built.NestedEntity)
	merged.Offset = merged.Offset || offset
	merged.Keyset = merged.Keyset || keyset
	merged.Params = unionParams(merged.Params, route.Params)
	merged.Routes++
	// The entity is the first one a route of this shape named, and is what a
	// reader is shown for the operation as a whole. Which entity answers for a
	// given key is EntityOf's business, because those two are not the same
	// question once a shape merges two routes.
	if merged.Entity == "" {
		merged.Entity = built.Entity
	}
	index.byShape[shapeKey] = merged
}

// as is found answering with entity: the keys the entity sends, each read on
// it, and the objects under them, in place of the empty answer of a route the
// record annotates with no entity. Everything else the operation says about
// the route, its params and its pagination, is the record's and is kept.
func (index *operationIndex) as(found operation, entity string) operation {
	response := index.record.FieldNames(entity)
	found.Entity = entity
	found.Response = response
	found.EntityOf = entityOf(entity, response)
	found.Nested = index.record.NestedNames(entity)
	found.NestedEntity = nestedEntityOf(index.record, entity)
	return found
}

// nestedEntityOf attributes, per field of entity that renders an entity of its
// own sending at least one key, every key of that object to that entity: the
// fields and keys [apilive.Document.NestedNames] lists, under the same rule,
// so the two maps always name one set of properties and keys.
func nestedEntityOf(record apilive.Document, entity string) map[string]map[string]string {
	resolved, _ := record.Resolve(entity)
	var out map[string]map[string]string
	for _, field := range resolved {
		byKey := entityOf(field.Using, record.FieldNames(field.Using))
		if byKey == nil {
			continue
		}
		if out == nil {
			out = map[string]map[string]string{}
		}
		out[field.Name] = byKey
	}
	return out
}

// unionNestedEntityOf merges two nested attributions property by property,
// the first entity to render a key under a property keeping it, as
// [unionEntityOf] does one level up.
func unionNestedEntityOf(a, b map[string]map[string]string) map[string]map[string]string {
	if len(a) == 0 {
		return b
	}
	out := maps.Clone(a)
	for property, byKey := range b {
		out[property] = unionEntityOf(out[property], byKey)
	}
	return out
}

// routePagination reads what the record says about a route's pagination.
//
// Offset is the route's declared params: page beside per_page is GitLab's
// offset pagination, 312 routes of the pinned record. Keyset is the record's
// keyset field, the places the route's code reaches a keyset paginator, and
// not the params: GitLab reads pagination=keyset without declaring it, so 22
// of the 53 routes whose code reaches one declare no cursor, and the ten that
// declare per_page without page, which is how this used to be read, are
// among those 53 and are the smallest part of them. The two are independent,
// since a route GitLab can page by keyset still pages by offset by default.
// A route taking neither answers with everything it has.
func routePagination(route apilive.Route) (offset, keyset bool) {
	_, perPage := route.Params["per_page"]
	_, page := route.Params["page"]
	return perPage && page, route.PagesByKeyset()
}

// unionParams merges two routes' declared params. A param both declare keeps
// the first route's description and is required when either route requires it,
// since the claim a finding rests on is that GitLab lets a caller leave the
// param out, and a route that demands it refutes that claim.
//
// The first map is never written into: it is the record's own, shared by every
// reader of that route.
func unionParams(a, b map[string]apilive.Param) map[string]apilive.Param {
	if len(a) == 0 {
		return b
	}
	if len(b) == 0 {
		return a
	}
	out := maps.Clone(a)
	for name, param := range b {
		taken, known := out[name]
		if !known {
			out[name] = param
			continue
		}
		taken.Required = taken.Required || param.Required
		out[name] = taken
	}
	return out
}

// entityOf attributes every key of one route's response to the entity that
// renders it, which is the whole response for an unmerged route.
func entityOf(entity string, response []string) map[string]string {
	if entity == "" || len(response) == 0 {
		return nil
	}
	byField := make(map[string]string, len(response))
	for _, name := range response {
		byField[name] = entity
	}
	return byField
}

// unionEntityOf merges two attributions, the first entity to render a key
// keeping it. Two routes of one shape agree on almost every key they share,
// and where they do not, the first is the one the operation is named for.
func unionEntityOf(a, b map[string]string) map[string]string {
	if len(a) == 0 {
		return b
	}
	out := maps.Clone(a)
	for name, entity := range b {
		if out[name] == "" {
			out[name] = entity
		}
	}
	return out
}

// lookup finds the operation a recorded request names, and says how. When the
// match needed a literal segment of ours to stand where Grape has a
// placeholder, that segment is returned: it is a fixture value the recorder
// failed to recognize as an identifier. A route's splat is no placeholder to
// either key, so a path one holds is found last, through the one reading of
// the routes that knows what a splat takes, which leaves the two rules above
// as they stand: it finds no route with no splat and no declared placeholder.
func (index *operationIndex) lookup(method, path string) (operation, matchQuality, string) {
	if found, ok := index.byPath[method+" "+path]; ok {
		return found, matchExact, ""
	}
	if found, ok := index.byShape[method+" "+pathShape(path)]; ok {
		return found, matchExact, ""
	}

	// One literal segment at a time, because two would stop being evidence
	// about a specific segment and start being a search for any operation of
	// the right length.
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if segment == "" || strings.HasPrefix(segment, ":") {
			continue
		}
		trial := make([]string, len(segments))
		copy(trial, segments)
		trial[i] = placeholder
		if found, ok := index.byShape[method+" "+pathShape(strings.Join(trial, "/"))]; ok {
			return found, matchLoose, segment
		}
	}
	if route, _ := index.routes.MatchAcross(method, path, apilive.SlashPlaceholders); route != nil {
		// Every spelling of a route is indexed as that route, so the first
		// answers for it.
		return index.byPath[method+" "+apilive.ExpandOptional(apilive.NormalizePath(route.Path))[0]], matchAcross, ""
	}
	return operation{}, matchNone, ""
}

// valuedLiteral finds the route a loose match met when the literal segment
// that needed a placeholder is one of the values the record declares that
// placeholder takes: GET /groups/:id/integrations/datadog is
// GET /groups/:id/integrations/:slug, whose slug the record lists datadog
// among. It answers with that route's own operation rather than with the
// union of its shape, and false when no route declares the literal a value of
// the placeholder at its position.
func (index *operationIndex) valuedLiteral(method, path, literal string) (operation, bool) {
	route, ok := index.routes.Match(method, path)
	if !ok || literal == "" {
		return operation{}, false
	}
	requested := strings.Split(strings.Trim(path, "/"), "/")
	for _, spelling := range apilive.ExpandOptional(apilive.NormalizePath(route.Path)) {
		written := strings.Split(strings.Trim(spelling, "/"), "/")
		if len(written) != len(requested) {
			continue
		}
		for i, segment := range requested {
			name, placeholder := strings.CutPrefix(written[i], ":")
			if segment != literal || !placeholder || !slices.Contains(route.Params[name].Values, literal) {
				continue
			}
			found, indexed := index.byPath[method+" "+spelling]
			return found, indexed
		}
	}
	return operation{}, false
}

// pathShape reduces a path to its segments with every placeholder collapsed, so
// two spellings of the same endpoint meet.
func pathShape(path string) string {
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if strings.HasPrefix(segment, ":") {
			segments[i] = placeholder
		}
	}
	return strings.Join(segments, "/")
}

// unionNested merges two operations' nested property maps, property by
// property, for the same reason the name lists are unioned: two operations can
// share a shape, and taking one arbitrarily would report the other's nested
// fields as unpublished.
func unionNested(a, b map[string][]string) map[string][]string {
	if len(a) == 0 {
		return b
	}
	out := maps.Clone(a)
	for property, names := range b {
		out[property] = union(out[property], names)
	}
	return out
}

// union merges two sorted name lists without duplicates.
func union(a, b []string) []string {
	if len(a) == 0 {
		return b
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, name := range list {
			if !seen[name] {
				seen[name] = true
				out = append(out, name)
			}
		}
	}
	sort.Strings(out)
	return out
}
