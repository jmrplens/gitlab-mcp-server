// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbitrecord

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/provenance"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
)

// SchemaVersion is the shape of this record. A reader refuses a version it
// was not written for rather than guessing at a field that moved. Version 2
// added the query DSL the record was taken against to its source, by the
// JSON DSL's $id and version. Version 3 replaced them with the GQL grammar
// ([Source.QueryGrammar]), since GitLab.com reads every query as GQL from
// 2026-10-15 and answers 404 where it served the JSON DSL, and its query
// calls are written in GQL, the gql table of a query among them (issue
// 1414). A record that still pins the JSON DSL is therefore refused by its
// version, and one of version 3 that carries the old keys anyway is not in
// the form [Encode] writes, which the generator's -check refuses. Version 4
// records the calls GitLab.com answers since it removed five of the six Orbit
// REST routes on 2026-10-27 and -28: a call may be sent to GitLab's GraphQL
// endpoint ([GraphQLPath]) or to the Orbit MCP endpoint, so a request names the
// operation it asked ([Request.Operation]) and its arguments, and a response
// says where in the body its key tree is taken from ([Response.Root]). The
// status and indexing calls lost their llm variants with the routes, since
// GraphQL has one shape.
const SchemaVersion = 4

// GraphQLPath is the path a call to GitLab's GraphQL endpoint is recorded
// under. Every other call is recorded below /api/v4, which is where the Orbit
// REST and MCP routes are.
const GraphQLPath = "/api/graphql"

// DefaultDir is where the record lives, beside the other pinned records.
const DefaultDir = "docs/development"

// FileName is the record's name on disk.
const FileName = "orbit-responses.json"

// Instance is the one GitLab that serves Orbit, and so the one a record may
// be taken from.
const Instance = "https://gitlab.com"

// Root is the path of the response body itself.
const Root = "$"

// Element is the segment suffix for the elements of an array: the elements
// of the array at "domains" are at "domains[]", and a bare array body's at
// "[]".
const Element = "[]"

// The kinds a key can be recorded with: the six JSON kinds, and Text for a
// body that is not JSON at all, which is what the llm answer to a query is.
const (
	KindObject  = "object"
	KindArray   = "array"
	KindString  = "string"
	KindNumber  = "number"
	KindBoolean = "boolean"
	KindNull    = "null"
	KindText    = "text"
)

// Document is the committed record.
type Document struct {
	SchemaVersion int    `json:"schema_version"`
	Note          string `json:"note"`
	Source        Source `json:"source"`
	// Freeze, when set, says the record is held as it is and names the issue
	// that blocks a refresh. It is for the span where Orbit cannot be reached
	// to re-record (the open source group reads TRIAL_NOT_ELIGIBLE on
	// GitLab.com and the end-to-end license is refused self-managed), so the
	// only evidence is the last recording: the marker says so in the file
	// rather than leaving a reader to infer it. It changes no date, so the
	// provenance window still counts down and the gate still fails when the
	// window closes, with the reason already written here.
	Freeze *Freeze `json:"freeze,omitempty"`
	// Calls are the recorded calls, sorted by action and variant.
	Calls []Call `json:"calls"`
	// Unrecorded are the expected calls the recording could not make and had
	// no earlier answer to carry for, each with the reason, sorted by action
	// and variant. A recording leaves a call here only when it was told GitLab
	// might refuse the account (gen_orbit_record -allow-unanswered) and GitLab
	// refused it or answered it with null.
	Unrecorded []Unrecorded `json:"unrecorded,omitempty"`
}

// Freeze marks a record held as it is because it cannot be refreshed, and
// names the issue that tracks the block.
type Freeze struct {
	// Reason says why the record cannot be refreshed, in the words a reader
	// needs to judge whether the block still holds.
	Reason string `json:"reason"`
	// Issue is this repository's issue that tracks the block, the one a reader
	// follows for when a refresh becomes possible again.
	Issue int `json:"issue"`
}

// Unrecorded is one expected call a recording could not make.
type Unrecorded struct {
	Action  string `json:"action"`
	Variant string `json:"variant"`
	// Reason is what GitLab answered and when, in the words a reader needs to
	// tell whether a new recording can make the call.
	Reason string `json:"reason"`
}

// ID is the unrecorded call's identity.
func (u Unrecorded) ID() CallID { return CallID{Action: u.Action, Variant: u.Variant} }

// Source is what the record was taken from and when.
type Source struct {
	// Instance is the GitLab the calls were made against.
	Instance string `json:"instance"`
	// OrbitVersion is the Knowledge Graph service version GitLab.com
	// reported in the status call, which is what moves between two
	// recordings far more often than GitLab's own release does.
	OrbitVersion string `json:"orbit_version"`
	// QueryGrammar names the query language GitLab.com published beside the
	// answers (orbit.dsl, raw): the description of the query_graph command,
	// which is the GQL grammar, and the JSON Schema of its input, as
	// [GrammarStamp] writes them. GQL carries no version of its own the way
	// the JSON DSL's $id and version field did, so the stamp is a digest of
	// what GitLab says the language is, which moves whenever GitLab says it
	// differently. It is the drift alarm issue 1031 asked for: [Diff] reports
	// it changing, so a recording fails until somebody has read orbit.query's
	// guidance against the new language and committed the record.
	QueryGrammar string `json:"query_grammar"`
	// Namespace is the fixture namespace the indexing status and the query
	// were asked about (test/fixtures/orbit, docs/development/orbit-fixtures.md).
	Namespace string `json:"namespace"`
	// RetrievedAt is the day of the recording, YYYY-MM-DD.
	RetrievedAt string `json:"retrieved_at"`
}

// Call is one handler invocation and what GitLab answered it with.
type Call struct {
	// Action is the canonical action ID whose handler made the call.
	Action string `json:"action"`
	// Variant tells two calls of one action apart: the response format it
	// asked for, what else it asked (an expanded node), or "default" for a
	// route that takes no parameter and so has one answer.
	Variant string `json:"variant"`
	// Output is the Go type the handler returned, repository relative
	// (internal/tools/orbit.StatusOutput). It is what the audit judges
	// against the keys below.
	Output string `json:"output"`
	// RetrievedAt is the day the call was answered when it is not the
	// record's own: a call carried from an earlier recording because GitLab
	// refused the account on the day of this one, while the request the
	// handler builds was still the one that recording made. Empty for a call
	// made on [Source.RetrievedAt].
	RetrievedAt string   `json:"retrieved_at,omitempty"`
	Request     Request  `json:"request"`
	Response    Response `json:"response"`
}

// SameRequest reports whether two calls sent the same request, by every name
// the record keeps of one, which is what carrying an answer from an earlier
// recording rests on.
func (c Call) SameRequest(other Call) bool {
	a, b := c.Request, other.Request
	return a.Method == b.Method && a.Path == b.Path && a.Operation == b.Operation &&
		slices.Equal(sortedCopy(a.Query), sortedCopy(b.Query)) &&
		slices.Equal(sortedCopy(a.Body), sortedCopy(b.Body)) &&
		slices.Equal(sortedCopy(a.Arguments), sortedCopy(b.Arguments))
}

// Request is what the handler sent, by name only.
type Request struct {
	Method string `json:"method"`
	// Path is the route below /api/v4, or [GraphQLPath].
	Path string `json:"path"`
	// Query are the query parameter names the handler sent, sorted.
	Query []string `json:"query,omitempty"`
	// Body are the top-level names of the JSON body the handler sent, sorted.
	Body []string `json:"body,omitempty"`
	// Operation is what the request asked of an endpoint that serves more than
	// one thing at one route: a GraphQL document's type and name ("query
	// OrbitServiceStatus"), or an MCP request's method and the tool it calls
	// ("tools/call list_commands"). Empty for a REST route.
	Operation string `json:"operation,omitempty"`
	// Arguments are the names of what the operation was asked with, sorted:
	// a GraphQL document's variables, or the MCP tool's arguments.
	Arguments []string `json:"arguments,omitempty"`
}

// Response is what GitLab answered, reduced to its key tree.
type Response struct {
	Status int `json:"status"`
	// ContentType is the media type without its parameters.
	ContentType string `json:"content_type"`
	// Root is where in the body the key tree is taken from: a path below a
	// GraphQL answer's data ("data.orbit.serviceStatus"), whose connections are
	// recorded as the lists they page, the JSON-RPC result of an MCP answer
	// ("result"), or the text of an MCP tool result ("result.content[].text"),
	// decoded when it is JSON. Empty for the whole body, which is a REST
	// route's.
	Root string `json:"root,omitempty"`
	// RootContentType is the media type of what the root holds when it is not
	// the whole body: application/json, or text/plain for an MCP tool's text
	// that is not JSON.
	RootContentType string `json:"root_content_type,omitempty"`
	// Keys is every path the body carried, sorted, the body itself first.
	Keys []Key `json:"keys"`
}

// Key is one path of a response body and the kinds seen there.
type Key struct {
	Path  string   `json:"path"`
	Kinds []string `json:"kinds"`
	// Verbatim marks a subtree recorded as its root only, because its keys
	// are data rather than a response shape. Nothing below it is recorded.
	Verbatim bool `json:"verbatim,omitempty"`
}

// CallID names one recorded call.
type CallID struct {
	Action  string
	Variant string
}

// String renders the ID the way the report and the diff spell a call.
func (id CallID) String() string { return id.Action + " (" + id.Variant + ")" }

// ID is the call's identity in the record.
func (c Call) ID() CallID { return CallID{Action: c.Action, Variant: c.Variant} }

// The fifteen read-only Orbit actions a record holds calls of, spelled once
// here and read by the generator that makes the calls, since most of them are
// called once per response format. The six mutations are not recorded: a
// recording only reads.
const (
	StatusAction         = "orbit.status"
	SchemaAction         = "orbit.schema"
	ToolsAction          = "orbit.tools"
	DSLAction            = "orbit.dsl"
	QueryAction          = "orbit.query"
	GraphStatusAction    = "orbit.graph_status"
	QueryTemplatesAction = "orbit.query_templates"
	ResponseFormatAction = "orbit.response_format"
	CommandListAction    = "orbit.command_list"
	SkillListAction      = "orbit.skill_list"
	SkillGetAction       = "orbit.skill_get"
	SkillFileAction      = "orbit.skill_file"
	NamedQueryAction     = "orbit.named_query"
	ContextAction        = "orbit.context"
	GrepAction           = "orbit.grep"
)

// FileDefinitionsVariant is the variant of the named query call that runs
// file_definitions on one fixture file, spelled once here for the generator
// that makes it.
const FileDefinitionsVariant = "file_definitions"

// ExpectedCalls is every call a whole record holds, in the order the
// generator makes them. The status call comes first because it carries the
// version the record is stamped with. The status and the indexing status have
// one call each since GitLab answers both through GraphQL, which has no llm
// rendering: "default" for the status, which takes no argument, and
// "full_path" for the indexing status, asked by the fixture namespace's path.
// The query templates are GraphQL's too, and the skill list takes no argument,
// so both are "default"; one skill is read by its "name" and one of its files
// by its "path". Every other action renders the response formats its handler
// takes, one call each. The named query is asked once more, raw, for the
// definitions of one fixture file ("file_definitions"): its answer carries the
// line each definition starts on, which repository.file_get's guidance sends a
// model to (issue 1712), so the record holds the keys that answer has.
func ExpectedCalls() []CallID {
	return []CallID{
		{Action: StatusAction, Variant: "default"},
		{Action: SchemaAction, Variant: "raw"},
		{Action: SchemaAction, Variant: "llm"},
		{Action: SchemaAction, Variant: "expand"},
		{Action: ToolsAction, Variant: "default"},
		{Action: DSLAction, Variant: "raw"},
		{Action: DSLAction, Variant: "llm"},
		{Action: QueryAction, Variant: "raw"},
		{Action: QueryAction, Variant: "llm"},
		{Action: QueryAction, Variant: "gql"},
		{Action: GraphStatusAction, Variant: "full_path"},
		{Action: QueryTemplatesAction, Variant: "default"},
		{Action: ResponseFormatAction, Variant: "raw"},
		{Action: ResponseFormatAction, Variant: "llm"},
		{Action: CommandListAction, Variant: "raw"},
		{Action: CommandListAction, Variant: "llm"},
		{Action: SkillListAction, Variant: "default"},
		{Action: SkillGetAction, Variant: "name"},
		{Action: SkillFileAction, Variant: "path"},
		{Action: NamedQueryAction, Variant: "raw"},
		{Action: NamedQueryAction, Variant: "llm"},
		{Action: NamedQueryAction, Variant: "gql"},
		{Action: NamedQueryAction, Variant: FileDefinitionsVariant},
		{Action: ContextAction, Variant: "raw"},
		{Action: ContextAction, Variant: "llm"},
		{Action: GrepAction, Variant: "raw"},
		{Action: GrepAction, Variant: "llm"},
	}
}

// Path is where the record lives under a directory.
func Path(dir string) string { return filepath.Join(dir, FileName) }

// Read loads the record on disk under dir, through [Decode].
func Read(dir string) (Document, error) {
	raw, err := os.ReadFile(Path(dir))
	if err != nil {
		return Document{}, fmt.Errorf("reading the Orbit response record: %w", err)
	}
	return Decode(raw)
}

// Decode reads a record from its bytes, wherever they came from: the file on
// disk, or the version a commit holds.
//
// A schema version this build was not written for is refused rather than
// decoded, for the reason [SchemaVersion] gives.
func Decode(raw []byte) (Document, error) {
	doc, err := unmarshal(raw)
	if err != nil {
		return Document{}, err
	}
	if doc.SchemaVersion != SchemaVersion {
		return Document{}, fmt.Errorf(
			"the Orbit response record is schema version %d and this build reads version %d: regenerate it with make gen-orbit-record",
			doc.SchemaVersion, SchemaVersion,
		)
	}
	return doc, nil
}

// carriedSchemaVersion is the oldest schema version a call can be carried
// from: version 3's calls carry every name version 4 keeps of a REST request
// and its answer, and lack only what a GraphQL or MCP call adds, which a REST
// call does not have.
const carriedSchemaVersion = 3

// DecodeCarried reads a record whose calls a new recording may carry: one of
// this version, or of a version whose calls this one reads unchanged. It is
// how a recording made while GitLab refuses the account keeps the answers an
// earlier one got to the same requests (see [Call.RetrievedAt]); everything
// else reads a record through [Decode].
func DecodeCarried(raw []byte) (Document, error) {
	doc, err := unmarshal(raw)
	if err != nil {
		return Document{}, err
	}
	if doc.SchemaVersion < carriedSchemaVersion || doc.SchemaVersion > SchemaVersion {
		return Document{}, fmt.Errorf(
			"the Orbit response record is schema version %d and this build reads versions %d to %d: regenerate it with make gen-orbit-record",
			doc.SchemaVersion, carriedSchemaVersion, SchemaVersion,
		)
	}
	return doc, nil
}

// unmarshal decodes a record's bytes, whatever its version.
func unmarshal(raw []byte) (Document, error) {
	var doc Document
	if decodeErr := json.Unmarshal(raw, &doc); decodeErr != nil {
		return Document{}, fmt.Errorf("decoding the Orbit response record: %w", decodeErr)
	}
	return doc, nil
}

// Encode renders a record in its canonical form: calls sorted by action and
// variant, keys by path, kinds and parameter names alphabetically, indented
// so a re-recording is a readable diff. A committed record that is not in
// this form was edited by hand or written by another build, which is what
// the generator's -check holds it to.
func Encode(doc Document) []byte {
	canonical := Canonical(doc)
	// Marshaling a struct of strings, numbers, booleans and slices of them
	// cannot fail, and this repository's rule for that is to say so at the
	// leaf rather than carry a branch no test can reach.
	return append(cmdutil.Must(json.MarshalIndent(canonical, "", "  ")), '\n')
}

// Canonical returns a copy of doc with every list in its sorted order. The
// input is left as it was.
func Canonical(doc Document) Document {
	out := doc
	out.Calls = make([]Call, len(doc.Calls))
	for i, call := range doc.Calls {
		call.Request.Query = sortedCopy(call.Request.Query)
		call.Request.Body = sortedCopy(call.Request.Body)
		call.Request.Arguments = sortedCopy(call.Request.Arguments)
		keys := make([]Key, len(call.Response.Keys))
		for j, key := range call.Response.Keys {
			key.Kinds = sortedCopy(key.Kinds)
			keys[j] = key
		}
		SortKeys(keys)
		call.Response.Keys = keys
		out.Calls[i] = call
	}
	slices.SortStableFunc(out.Calls, func(a, b Call) int {
		return cmp.Or(strings.Compare(a.Action, b.Action), strings.Compare(a.Variant, b.Variant))
	})
	out.Unrecorded = slices.Clone(doc.Unrecorded)
	slices.SortStableFunc(out.Unrecorded, func(a, b Unrecorded) int {
		return cmp.Or(strings.Compare(a.Action, b.Action), strings.Compare(a.Variant, b.Variant))
	})
	return out
}

// SortKeys orders keys by path, the root before every other path, which is
// where a reader looks for what the body was.
func SortKeys(keys []Key) {
	slices.SortStableFunc(keys, func(a, b Key) int { return strings.Compare(keyOrder(a.Path), keyOrder(b.Path)) })
}

// keyOrder is the sort key of a path: the root sorts first.
func keyOrder(path string) string {
	if path == Root {
		return ""
	}
	return path
}

// sortedCopy returns names sorted, as a new slice, or nil for none.
func sortedCopy(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	return slices.Sorted(slices.Values(names))
}

// keyPattern is what a key name may be: an identifier, which is how GitLab's
// code names a key. It refuses a key that cannot be a name (a path, a dotted
// or dashed string, a number), which is what most data spells, and nothing
// more: a map keyed by identifier-shaped data (node type names, metric names,
// a namespace such as acme) passes it and would spell its keys as paths.
// Such a subtree is kept out only by naming its path verbatim where the call
// is recorded, which is a reading of GitLab's source and not a check.
var keyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidKey reports whether an object key of an answer is a key name.
func ValidKey(key string) bool {
	return keyPattern.MatchString(key)
}

// segmentPattern is what one path segment may be: a key name, a key name
// followed by element markers, or element markers alone, which is how the
// elements of a bare array body begin a path.
var segmentPattern = regexp.MustCompile(`^(?:[A-Za-z_][A-Za-z0-9_]*(?:\[\])*|(?:\[\])+)$`)

// ValidSegment reports whether one segment of a path is one of the shapes
// segmentPattern allows.
func ValidSegment(segment string) bool {
	return segmentPattern.MatchString(segment)
}

// Parent is the path one level up, the root for a top-level key.
func Parent(path string) string {
	if trimmed, isElement := strings.CutSuffix(path, Element); isElement {
		if trimmed == "" {
			return Root
		}
		return trimmed
	}
	if parent, _, found := strings.CutLast(path, "."); found {
		return parent
	}
	return Root
}

// Child is the path of a key under parent.
func Child(parent, key string) string {
	if parent == Root {
		return key
	}
	return parent + "." + key
}

// ElementOf is the path of the elements of the array at parent.
func ElementOf(parent string) string {
	if parent == Root {
		return Element
	}
	return parent + Element
}

// Elided is a path with its element markers removed, which is how a Go
// field path reads: "system.components[].name" is "system.components.name",
// and the elements of a bare array body are the body.
func Elided(path string) string {
	if path == Root {
		return ""
	}
	elided := strings.ReplaceAll(path, Element, "")
	return strings.Trim(elided, ".")
}

// validKinds is every kind a key may carry.
var validKinds = map[string]bool{
	KindObject: true, KindArray: true, KindString: true, KindNumber: true,
	KindBoolean: true, KindNull: true, KindText: true,
}

// subject is how the provenance verdict names this record.
var subject = provenance.Subject{
	Noun:        "record",
	Consequence: "the Knowledge Graph API is in beta and moves weekly, so a record this old can no longer report a key GitLab.com added or dropped since",
}

// Problems reports every way a record fails to be a whole, current and
// value-free recording of the expected calls. It judges the document as
// decoded; whether the file is in canonical form is the caller's question,
// since only the caller holds the bytes.
func Problems(doc Document, now time.Time) []string {
	var problems []string
	if doc.Source.Instance != Instance {
		problem := fmt.Sprintf("the record was taken from %q, not %s: no other instance serves Orbit, so nothing else can say what it answers",
			doc.Source.Instance, Instance)
		problems = append(problems, problem)
	}
	if doc.Source.OrbitVersion == "" {
		problems = append(problems, "the record names no Orbit version: nothing can then say which Knowledge Graph service it speaks for")
	}
	if problem := grammarProblem(doc.Source.QueryGrammar); problem != "" {
		problems = append(problems, problem)
	}
	if doc.Source.Namespace == "" {
		problems = append(problems, "the record names no fixture namespace: the indexing status and the query were asked about something nobody can find again")
	}
	problems = append(problems, provenance.Problems(subject, doc.Source.RetrievedAt, now)...)
	problems = append(problems, freezeProblems(doc.Freeze)...)
	problems = append(problems, callSetProblems(doc.Calls, doc.Unrecorded)...)
	for _, call := range doc.Calls {
		problems = append(problems, callProblems(call)...)
		problems = append(problems, carriedProblems(call, doc.Source.RetrievedAt, now)...)
	}
	return problems
}

// carriedProblems reports a carried call whose day is not a day, is later than
// the record's own, or has aged past the window every pinned record is held
// to: carrying an answer keeps the call judged, and never keeps it current.
func carriedProblems(call Call, recordDay string, now time.Time) []string {
	if call.RetrievedAt == "" {
		return nil
	}
	carried, err := time.Parse(time.DateOnly, call.RetrievedAt)
	if err != nil {
		return []string{fmt.Sprintf("%s says it was answered on %q, which is not a day", call.ID(), call.RetrievedAt)}
	}
	if recorded, recordErr := time.Parse(time.DateOnly, recordDay); recordErr == nil && carried.After(recorded) {
		return []string{fmt.Sprintf("%s says it was answered on %s, after the record itself (%s)", call.ID(), call.RetrievedAt, recordDay)}
	}
	var problems []string
	for _, problem := range provenance.Problems(subject, call.RetrievedAt, now) {
		problems = append(problems, call.ID().String()+", carried: "+problem)
	}
	return problems
}

// freezeProblems reports a freeze marker that names no reason or no tracking
// issue: a freeze that does not say why it is held, or does not name the issue a
// reader follows for when a refresh becomes possible, excuses nothing. An
// absent marker is no problem; a record is frozen only when it says so.
func freezeProblems(freeze *Freeze) []string {
	if freeze == nil {
		return nil
	}
	var problems []string
	if strings.TrimSpace(freeze.Reason) == "" {
		problems = append(problems, "the record's freeze names no reason: a freeze says why the record cannot be refreshed, or it excuses nothing")
	}
	if freeze.Issue <= 0 {
		problems = append(problems, "the record's freeze names no tracking issue: a freeze names this repository's issue a reader follows for when a refresh becomes possible")
	}
	return problems
}

// grammarProblem reports a record's query grammar stamp that is missing or is
// not the digest a recording writes, or "" for one that is.
func grammarProblem(stamp string) string {
	if stamp == "" {
		return "the record names no query grammar: nothing can then say which query language orbit.query's guidance was checked against, and a change to it goes unreported"
	}
	if !grammarStampPattern.MatchString(stamp) {
		return fmt.Sprintf("the record names the query grammar as %q, which is not the sha256: digest a recording writes", stamp)
	}
	return ""
}

// callSetProblems reports an expected call the record neither holds nor says
// why it could not make, one it holds twice or both holds and lists as
// unrecorded, one it lists unrecorded without a reason, and one nothing
// expects.
func callSetProblems(calls []Call, unrecorded []Unrecorded) []string {
	count := map[CallID]int{}
	for _, call := range calls {
		count[call.ID()]++
	}
	skipped := map[CallID]bool{}
	var problems []string
	for _, entry := range unrecorded {
		if skipped[entry.ID()] {
			problems = append(problems, fmt.Sprintf("%s is listed as unrecorded twice", entry.ID()))
		}
		skipped[entry.ID()] = true
		if strings.TrimSpace(entry.Reason) == "" {
			problems = append(problems, fmt.Sprintf("%s is listed as unrecorded with no reason: a reader cannot tell whether a new recording can make it", entry.ID()))
		}
	}
	expected := map[CallID]bool{}
	for _, id := range ExpectedCalls() {
		expected[id] = true
		switch count[id] {
		case 0:
			if !skipped[id] {
				problems = append(problems, fmt.Sprintf("%s is not recorded: the audit cannot judge what its handler returns", id))
			}
		case 1:
			if skipped[id] {
				problems = append(problems, fmt.Sprintf("%s is both recorded and listed as unrecorded", id))
			}
		default:
			problems = append(problems, fmt.Sprintf("%s is recorded %d times: a reader could not say which answer the audit read", id, count[id]))
		}
	}
	for _, call := range calls {
		if !expected[call.ID()] {
			problems = append(problems, fmt.Sprintf("%s is recorded and no generator run makes it", call.ID()))
		}
	}
	for _, entry := range unrecorded {
		if !expected[entry.ID()] {
			problems = append(problems, fmt.Sprintf("%s is listed as unrecorded and no generator run makes it", entry.ID()))
		}
	}
	return problems
}

// callProblems reports what makes one call unusable: an answer that was not
// a success, a request that is not an Orbit route, and a key tree that does
// not hold together.
func callProblems(call Call) []string {
	id := call.ID()
	var problems []string
	if !strings.Contains(call.Output, ".") {
		problems = append(problems, fmt.Sprintf("%s names no output type the audit can find (%q)", id, call.Output))
	}
	if !strings.HasPrefix(call.Request.Path, "/orbit/") && call.Request.Path != GraphQLPath {
		problems = append(problems, fmt.Sprintf("%s was sent to %q, which is neither an Orbit route nor GitLab's GraphQL endpoint", id, call.Request.Path))
	}
	if call.Request.Path == GraphQLPath && call.Request.Operation == "" {
		problems = append(problems, fmt.Sprintf("%s was sent to GitLab's GraphQL endpoint and names no operation, so nobody can say which document was answered", id))
	}
	if call.Response.Status != 200 {
		problems = append(problems, fmt.Sprintf("%s was answered %d: a refusal records no shape, so the call would judge nothing", id, call.Response.Status))
	}
	return append(problems, keyProblems(id, call.Response.Keys)...)
}

// keyProblems reports a key tree without its root, a path that is not made of
// key names, a path whose parent is not recorded, a kind that is not one, and
// a key recorded below a verbatim one.
func keyProblems(id CallID, keys []Key) []string {
	recorded := make(map[string]Key, len(keys))
	for _, key := range keys {
		recorded[key.Path] = key
	}
	var problems []string
	if _, hasRoot := recorded[Root]; !hasRoot {
		problems = append(problems, fmt.Sprintf("%s records no body (%s): the rest of its tree hangs from nothing", id, Root))
	}
	for _, key := range keys {
		problems = append(problems, keyShapeProblems(id, key)...)
		if key.Path == Root {
			continue
		}
		parent, hasParent := recorded[Parent(key.Path)]
		switch {
		case !hasParent:
			problems = append(problems, fmt.Sprintf("%s records %q and not its parent %q", id, key.Path, Parent(key.Path)))
		case parent.Verbatim:
			problems = append(problems, fmt.Sprintf("%s records %q below %q, which is verbatim and records nothing under it", id, key.Path, parent.Path))
		}
	}
	return problems
}

// keyShapeProblems reports a path whose segments are not key names, and kinds
// that are missing or are not kinds.
func keyShapeProblems(id CallID, key Key) []string {
	var problems []string
	if key.Path != Root {
		for segment := range strings.SplitSeq(key.Path, ".") {
			if !ValidSegment(segment) {
				problems = append(problems, fmt.Sprintf("%s records %q, whose segment %q is not a key name: a record holds names and never values", id, key.Path, segment))
				break
			}
		}
	}
	if len(key.Kinds) == 0 {
		problems = append(problems, fmt.Sprintf("%s records %q with no kind", id, key.Path))
	}
	for _, kind := range key.Kinds {
		if !validKinds[kind] {
			problems = append(problems, fmt.Sprintf("%s records %q as %q, which is not a kind", id, key.Path, kind))
		}
	}
	return problems
}

// grammarStampPattern is the shape of a [GrammarStamp].
var grammarStampPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// GrammarStamp is how a record names the query language GitLab.com
// published: "sha256:" and the hex SHA-256 of the query command's
// description, a zero byte, and the JSON encoding of the JSON Schema of its
// input, whose object keys encoding/json writes sorted, so the same grammar
// stamps the same however it was decoded. A command with no description
// describes no language and stamps nothing, which [Problems] refuses.
func GrammarStamp(description string, parameters any) string {
	if description == "" {
		return ""
	}
	digest := sha256.New()
	digest.Write([]byte(description))
	digest.Write([]byte{0})
	// The input schema was decoded from JSON, so encoding it again cannot
	// fail, and this repository's rule for that is to say so at the leaf.
	digest.Write(cmdutil.Must(json.Marshal(parameters)))
	return "sha256:" + hex.EncodeToString(digest.Sum(nil))
}

// Diff lists what changed between two records, one line per change, sorted: a
// call added or dropped, a key added or dropped, a key's kinds changed, a key
// that became or stopped being verbatim, and the query grammar the record was
// taken against. The rest of the provenance and the request names are not
// compared, since a new day or Orbit version is what every recording brings
// and is not a change to the shape. The grammar is the exception because it
// is what orbit.query teaches a model: a grammar GitLab publishes differently
// is a language that guidance has not been read against yet (issues 1031 and
// 1414).
func Diff(before, after Document) []string {
	beforeCalls := callsByID(before.Calls)
	afterCalls := callsByID(after.Calls)
	var lines []string
	if before.Source.QueryGrammar != after.Source.QueryGrammar {
		lines = append(lines, fmt.Sprintf("~ query grammar: %s -> %s: read orbit.query's guidance against it",
			before.Source.QueryGrammar, after.Source.QueryGrammar))
	}
	for id, call := range afterCalls {
		previous, had := beforeCalls[id]
		if !had {
			lines = append(lines, fmt.Sprintf("+ %s: a call the previous record did not hold", id))
			continue
		}
		lines = append(lines, keyDiff(id, previous.Response.Keys, call.Response.Keys)...)
	}
	for id := range beforeCalls {
		if _, kept := afterCalls[id]; !kept {
			lines = append(lines, fmt.Sprintf("- %s: a call this recording did not make", id))
		}
	}
	sort.Strings(lines)
	return lines
}

// callsByID indexes calls by their identity.
func callsByID(calls []Call) map[CallID]Call {
	out := make(map[CallID]Call, len(calls))
	for _, call := range calls {
		out[call.ID()] = call
	}
	return out
}

// keyDiff lists the key changes of one call.
func keyDiff(id CallID, before, after []Key) []string {
	beforeKeys := make(map[string]Key, len(before))
	for _, key := range before {
		beforeKeys[key.Path] = key
	}
	afterKeys := make(map[string]Key, len(after))
	for _, key := range after {
		afterKeys[key.Path] = key
	}
	var lines []string
	for path, key := range afterKeys {
		previous, had := beforeKeys[path]
		if !had {
			lines = append(lines, fmt.Sprintf("+ %s: %s %s", id, path, strings.Join(key.Kinds, "|")))
			continue
		}
		if !slices.Equal(sortedCopy(previous.Kinds), sortedCopy(key.Kinds)) {
			lines = append(lines, fmt.Sprintf("~ %s: %s %s -> %s", id, path, strings.Join(sortedCopy(previous.Kinds), "|"), strings.Join(sortedCopy(key.Kinds), "|")))
			continue
		}
		if previous.Verbatim != key.Verbatim {
			lines = append(lines, fmt.Sprintf("~ %s: %s verbatim %t -> %t", id, path, previous.Verbatim, key.Verbatim))
		}
	}
	for path, key := range beforeKeys {
		if _, kept := afterKeys[path]; !kept {
			lines = append(lines, fmt.Sprintf("- %s: %s %s", id, path, strings.Join(key.Kinds, "|")))
		}
	}
	return lines
}
