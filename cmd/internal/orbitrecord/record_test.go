// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package orbitrecord

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// recordDay is the retrieval day every fixture carries, and judgedOn the day
// the checks are asked on, well inside the window.
const recordDay = "2026-09-27"

// queryGrammar and laterGrammar are two stamps of the GQL grammar in the form
// [GrammarStamp] writes them.
const (
	queryGrammar = "sha256:0d1f6f6c3d9e8a2b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3"
	laterGrammar = "sha256:9e8d7c6b5a4f3e2d1c0b9a8f7e6d5c4b3a2f1e0d9c8b7a6f5e4d3c2b1a0f9e8d"
)

var judgedOn = time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

// wholeRecord is a record that passes every check: each expected call once,
// answered 200 with a key tree that holds together.
func wholeRecord() Document {
	doc := Document{
		SchemaVersion: SchemaVersion,
		Note:          "fixture",
		Source:        Source{Instance: Instance, OrbitVersion: "0.130.0", QueryGrammar: queryGrammar, Namespace: "plens1", RetrievedAt: recordDay},
	}
	for _, id := range ExpectedCalls() {
		doc.Calls = append(doc.Calls, Call{
			Action:  id.Action,
			Variant: id.Variant,
			Output:  "internal/tools/orbit.StatusOutput",
			Request: Request{Method: "GET", Path: "/orbit/status", Query: []string{"response_format"}},
			Response: Response{Status: 200, ContentType: "application/json", Keys: []Key{
				{Path: Root, Kinds: []string{KindObject}},
				{Path: "system", Kinds: []string{KindObject}},
				{Path: "system.components", Kinds: []string{KindArray}},
				{Path: "system.components[]", Kinds: []string{KindObject}},
				{Path: "system.components[].name", Kinds: []string{KindString}},
			}},
		})
	}
	return doc
}

// TestExpectedCalls_AreTheTwentySevenInTheOrderTheGeneratorMakesThem pins the
// call set a whole record holds, every read-only Orbit action at least once.
// The status call is first because the record is stamped with the version it
// reports, and every other entry is one answer an output type is judged by:
// each response format a handler's source renders, the query's and the named
// query's gql tables among them. The GraphQL reads have one call each, since
// GraphQL renders no llm text, and so do the skill reads, which take no
// response format. The named query is asked a second time for a file's
// definitions, the outline issue 1712 decided this server reads from GitLab.
func TestExpectedCalls_AreTheTwentySevenInTheOrderTheGeneratorMakesThem(t *testing.T) {
	var got []string
	for _, id := range ExpectedCalls() {
		got = append(got, id.String())
	}
	want := []string{
		"orbit.status (default)",
		"orbit.schema (raw)", "orbit.schema (llm)", "orbit.schema (expand)",
		"orbit.tools (default)",
		"orbit.dsl (raw)", "orbit.dsl (llm)",
		"orbit.query (raw)", "orbit.query (llm)", "orbit.query (gql)",
		"orbit.graph_status (full_path)",
		"orbit.query_templates (default)",
		"orbit.response_format (raw)", "orbit.response_format (llm)",
		"orbit.command_list (raw)", "orbit.command_list (llm)",
		"orbit.skill_list (default)", "orbit.skill_get (name)", "orbit.skill_file (path)",
		"orbit.named_query (raw)", "orbit.named_query (llm)", "orbit.named_query (gql)", "orbit.named_query (file_definitions)",
		"orbit.context (raw)", "orbit.context (llm)",
		"orbit.grep (raw)", "orbit.grep (llm)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("ExpectedCalls() = %q, want %q", got, want)
	}
}

// TestCall_ID_IsItsActionAndVariant verifies a call's identity is exactly the
// two fields that tell recorded calls apart.
func TestCall_ID_IsItsActionAndVariant(t *testing.T) {
	call := Call{Action: "orbit.schema", Variant: "expand", Output: "ignored"}
	if got := call.ID(); got != (CallID{Action: "orbit.schema", Variant: "expand"}) {
		t.Errorf("ID() = %+v", got)
	}
}

// TestPath_IsTheFileUnderTheDirectory verifies where the record is read from.
func TestPath_IsTheFileUnderTheDirectory(t *testing.T) {
	if got := Path("docs/development"); got != filepath.Join("docs/development", "orbit-responses.json") {
		t.Errorf("Path() = %q", got)
	}
}

// TestRead_ACanonicalRecord_RoundTrips verifies that what Encode writes is
// what Read returns, which is the whole contract between the generator and
// every reader.
func TestRead_ACanonicalRecord_RoundTrips(t *testing.T) {
	dir := t.TempDir()
	doc := Canonical(wholeRecord())
	if err := os.WriteFile(Path(dir), Encode(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir)
	if err != nil {
		t.Fatalf("Read() error: %v", err)
	}
	if !reflect.DeepEqual(got, doc) {
		t.Errorf("Read() = %+v, want %+v", got, doc)
	}
}

// TestDecode_TheBytesOfARecord_RoundTrip verifies the reader of bytes that did
// not come from the file on disk, which is how the generator reads the record
// a commit holds: what Encode writes, Decode returns.
func TestDecode_TheBytesOfARecord_RoundTrip(t *testing.T) {
	doc := Canonical(wholeRecord())
	got, err := Decode(Encode(doc))
	if err != nil {
		t.Fatalf("Decode() error: %v", err)
	}
	if !reflect.DeepEqual(got, doc) {
		t.Errorf("Decode() = %+v, want %+v", got, doc)
	}
	if _, err = Decode([]byte(`{"schema_version": 0}`)); err == nil {
		t.Error("Decode() of another schema version = nil error, want it refused")
	}
}

// TestRead_WhatIsNotARecordOfThisBuild_IsRefused verifies the three ways a
// file fails to be read: it is not there, it is not JSON, and it is a schema
// version this build was not written for, which is refused rather than decoded
// into fields that mean something else.
func TestRead_WhatIsNotARecordOfThisBuild_IsRefused(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{name: "missing", want: "reading the Orbit response record"},
		{name: "not JSON", content: "{", want: "decoding the Orbit response record"},
		{name: "the schema version before the query DSL was recorded", content: `{"schema_version": 1}`, want: "schema version 1 and this build reads version 4: regenerate it with make gen-orbit-record"},
		{name: "the schema version that pinned the JSON query DSL", content: `{"schema_version": 2}`, want: "schema version 2 and this build reads version 4: regenerate it with make gen-orbit-record"},
		{name: "the schema version of the REST routes alone", content: `{"schema_version": 3}`, want: "schema version 3 and this build reads version 4: regenerate it with make gen-orbit-record"},
		{name: "a later schema version", content: `{"schema_version": 5}`, want: "schema version 5 and this build reads version 4: regenerate it with make gen-orbit-record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.content != "" {
				if err := os.WriteFile(Path(dir), []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			_, err := Read(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("Read() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestDecodeCarried_ReadsTheVersionsACallCanBeCarriedFrom verifies the
// versions a new recording may carry a call from: this one and version 3,
// whose calls carry every name a REST call has, and no other.
func TestDecodeCarried_ReadsTheVersionsACallCanBeCarriedFrom(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{name: "version 3", content: `{"schema_version": 3, "calls": [{"action": "orbit.query", "variant": "raw"}]}`},
		{name: "this version", content: `{"schema_version": 4}`},
		{name: "version 2", content: `{"schema_version": 2}`, want: "schema version 2 and this build reads versions 3 to 4"},
		{name: "version 5", content: `{"schema_version": 5}`, want: "schema version 5 and this build reads versions 3 to 4"},
		{name: "not JSON", content: `{`, want: "decoding the Orbit response record"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := DecodeCarried([]byte(tc.content))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("DecodeCarried() error = %v, want none", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("DecodeCarried() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestCall_SameRequest_ComparesEveryNameARequestKeeps verifies what carrying
// an answer rests on: two calls sent the same request when every name the
// record keeps of one agrees, whatever order the names were listed in.
func TestCall_SameRequest_ComparesEveryNameARequestKeeps(t *testing.T) {
	base := Call{Request: Request{Method: "POST", Path: "/orbit/mcp", Query: []string{"b", "a"}, Body: []string{"x"}, Operation: "tools/list", Arguments: []string{"q", "p"}}}
	cases := []struct {
		name string
		edit func(*Request)
		want bool
	}{
		{name: "the same, reordered", edit: func(r *Request) { r.Query = []string{"a", "b"}; r.Arguments = []string{"p", "q"} }, want: true},
		{name: "another method", edit: func(r *Request) { r.Method = "GET" }},
		{name: "another path", edit: func(r *Request) { r.Path = "/orbit/query" }},
		{name: "another operation", edit: func(r *Request) { r.Operation = "tools/call" }},
		{name: "another query", edit: func(r *Request) { r.Query = []string{"a"} }},
		{name: "another body", edit: func(r *Request) { r.Body = nil }},
		{name: "other arguments", edit: func(r *Request) { r.Arguments = []string{"p"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			other := base
			other.Request.Query = slices.Clone(base.Request.Query)
			tc.edit(&other.Request)
			if got := base.SameRequest(other); got != tc.want {
				t.Fatalf("SameRequest() = %t, want %t", got, tc.want)
			}
		})
	}
}

// TestEncode_WritesTheCanonicalFormAndLeavesTheInputAlone verifies every list
// is sorted, the root key first, an empty name list omitted, the output ends
// in a newline, and the caller's document is not reordered in place.
func TestEncode_WritesTheCanonicalFormAndLeavesTheInputAlone(t *testing.T) {
	doc := Document{SchemaVersion: SchemaVersion, Calls: []Call{
		{
			Action: "orbit.tools", Variant: "default", Request: Request{Query: []string{"b", "a"}, Body: []string{"z", "y"}, Arguments: []string{"n", "m"}},
			Response: Response{Keys: []Key{{Path: "b", Kinds: []string{KindString, KindNull}}, {Path: Root, Kinds: []string{KindObject}}, {Path: "a", Kinds: []string{KindNumber}}}},
		},
		{Action: "orbit.status", Variant: "raw"},
		{Action: "orbit.status", Variant: "llm", Request: Request{Query: []string{}}},
	}, Unrecorded: []Unrecorded{
		{Action: "orbit.query", Variant: "raw", Reason: "b"},
		{Action: "orbit.graph_status", Variant: "full_path", Reason: "a"},
	}}
	before := Encode(doc)

	canonical := Canonical(doc)
	var order []string
	for _, call := range canonical.Calls {
		order = append(order, call.ID().String())
	}
	if want := []string{"orbit.status (llm)", "orbit.status (raw)", "orbit.tools (default)"}; !slices.Equal(order, want) {
		t.Errorf("call order = %q, want %q", order, want)
	}
	tools := canonical.Calls[2]
	if !slices.Equal(tools.Request.Query, []string{"a", "b"}) || !slices.Equal(tools.Request.Body, []string{"y", "z"}) || !slices.Equal(tools.Request.Arguments, []string{"m", "n"}) {
		t.Errorf("names = %q, %q, %q, want sorted", tools.Request.Query, tools.Request.Body, tools.Request.Arguments)
	}
	if canonical.Unrecorded[0].Action != "orbit.graph_status" || doc.Unrecorded[0].Action != "orbit.query" {
		t.Errorf("unrecorded = %+v (input %+v), want the canonical copy sorted and the input left alone", canonical.Unrecorded, doc.Unrecorded)
	}
	var paths []string
	for _, key := range tools.Response.Keys {
		paths = append(paths, key.Path)
	}
	if !slices.Equal(paths, []string{Root, "a", "b"}) {
		t.Errorf("key order = %q, want the root first", paths)
	}
	if !slices.Equal(tools.Response.Keys[2].Kinds, []string{KindNull, KindString}) {
		t.Errorf("kinds = %q, want sorted", tools.Response.Keys[2].Kinds)
	}
	if canonical.Calls[0].Request.Query != nil {
		t.Errorf("an empty name list = %#v, want nil so it is omitted", canonical.Calls[0].Request.Query)
	}
	if doc.Calls[0].Action != "orbit.tools" || doc.Calls[0].Request.Query[0] != "b" || doc.Calls[0].Response.Keys[0].Path != "b" || doc.Calls[0].Response.Keys[0].Kinds[0] != KindString {
		t.Errorf("the input was reordered: %+v", doc.Calls[0])
	}
	if !strings.HasSuffix(string(before), "}\n") || strings.Contains(string(before), `"query": []`) {
		t.Errorf("Encode() = %s, want a trailing newline and no empty name list", before)
	}
	if string(before) != string(Encode(canonical)) {
		t.Error("Encode() of a document and of its canonical form differ")
	}
}

// TestValidKey_IsAnIdentifier verifies which object keys may become a path
// segment: an identifier, and nothing that cannot be a name. It pins the
// check's limit too: data that happens to be shaped like an identifier (a
// namespace, a metric name) passes, which is why a data-keyed subtree needs a
// verbatim path rather than this check.
func TestValidKey_IsAnIdentifier(t *testing.T) {
	cases := map[string]bool{
		"name": true, "_private": true, "Node2": true, "last_duration_ms": true,
		"plens1": true, "query_latency_p99_ms": true,
		"": false, "$defs": false, "2fa": false, "plens1/kg-fixtures": false, "a b": false, "a[]": false,
	}
	for key, want := range cases {
		t.Run(key, func(t *testing.T) {
			if got := ValidKey(key); got != want {
				t.Errorf("ValidKey(%q) = %t, want %t", key, got, want)
			}
		})
	}
}

// TestValidSegment_IsAKeyOrElementMarkers verifies the segments a recorded
// path may hold.
func TestValidSegment_IsAKeyOrElementMarkers(t *testing.T) {
	cases := map[string]bool{
		"name": true, "items[]": true, "matrix[][]": true, "[]": true, "[][]": true,
		"": false, "[": false, "items]": false, "[]name": false, "$ref": false, "a-b": false,
	}
	for segment, want := range cases {
		t.Run(segment, func(t *testing.T) {
			if got := ValidSegment(segment); got != want {
				t.Errorf("ValidSegment(%q) = %t, want %t", segment, got, want)
			}
		})
	}
}

// TestPathHelpers_WalkUpDownAndFlatten verifies the four path functions the
// generator builds paths with and the audit reads them by. A path that begins
// with a dot has an empty parent and never the root, so the check refuses it
// for a parent nothing records rather than taking it for a top-level key.
func TestPathHelpers_WalkUpDownAndFlatten(t *testing.T) {
	parents := map[string]string{
		"name": Root, "[]": Root, "[].name": "[]", "domains[]": "domains",
		"domains[].items[].count": "domains[].items[]", "a[][]": "a[]", "system.version": "system",
		".name": "",
	}
	for path, want := range parents {
		t.Run("parent of "+path, func(t *testing.T) {
			if got := Parent(path); got != want {
				t.Errorf("Parent(%q) = %q, want %q", path, got, want)
			}
		})
	}
	if got := Child(Root, "system"); got != "system" {
		t.Errorf("Child(root) = %q", got)
	}
	if got := Child("system", "version"); got != "system.version" {
		t.Errorf("Child(system) = %q", got)
	}
	if got := ElementOf(Root); got != "[]" {
		t.Errorf("ElementOf(root) = %q", got)
	}
	if got := ElementOf("domains"); got != "domains[]" {
		t.Errorf("ElementOf(domains) = %q", got)
	}
	elided := map[string]string{
		Root: "", "[]": "", "[].name": "name", "system.components[].name": "system.components.name", "a[][]": "a", "name": "name",
	}
	for path, want := range elided {
		t.Run("elided "+path, func(t *testing.T) {
			if got := Elided(path); got != want {
				t.Errorf("Elided(%q) = %q, want %q", path, got, want)
			}
		})
	}
}

// TestProblems_AWholeRecord_HasNone verifies the fixture every refusal below
// is a single edit of passes on its own, so each case proves its one rule.
func TestProblems_AWholeRecord_HasNone(t *testing.T) {
	if problems := Problems(wholeRecord(), judgedOn); len(problems) != 0 {
		t.Errorf("Problems() = %q, want none", problems)
	}
}

// TestProblems_ACallSaidToBeUnrecordedOrCarried_IsWhole verifies the two ways
// a recording made while GitLab refused the account stays whole: a call it
// could not make, listed with the reason, and a call carried from an earlier
// recording, dated by that recording and inside the window, and a GraphQL
// call naming its operation.
func TestProblems_ACallSaidToBeUnrecordedOrCarried_IsWhole(t *testing.T) {
	doc := wholeRecord()
	doc.Calls = doc.Calls[1:]
	doc.Unrecorded = []Unrecorded{{Action: StatusAction, Variant: "default", Reason: "POST /api/graphql answered 200 with null"}}
	doc.Calls[0].RetrievedAt = "2026-09-20"
	doc.Calls[1].Request = Request{Method: "POST", Path: GraphQLPath, Operation: "query OrbitSchema"}
	if problems := Problems(doc, judgedOn); len(problems) != 0 {
		t.Errorf("Problems() = %q, want none", problems)
	}
}

// TestProblems_EachDefect_IsNamed verifies every refusal the check makes, one
// edit of the whole record each, and that the message says what is wrong.
func TestProblems_EachDefect_IsNamed(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Document)
		want string
	}{
		{name: "another instance", edit: func(d *Document) { d.Source.Instance = "https://gitlab.example.com" }, want: `taken from "https://gitlab.example.com", not https://gitlab.com`},
		{name: "no version", edit: func(d *Document) { d.Source.OrbitVersion = "" }, want: "names no Orbit version"},
		{name: "no query grammar", edit: func(d *Document) { d.Source.QueryGrammar = "" }, want: "names no query grammar"},
		{name: "a query grammar that is no SHA-256", edit: func(d *Document) { d.Source.QueryGrammar = "sha256:12.1.10" }, want: `names the query grammar as "sha256:12.1.10"`},
		{name: "no namespace", edit: func(d *Document) { d.Source.Namespace = "" }, want: "names no fixture namespace"},
		{name: "no date", edit: func(d *Document) { d.Source.RetrievedAt = "yesterday" }, want: `taken on "yesterday", which is not a date`},
		{name: "a future date", edit: func(d *Document) { d.Source.RetrievedAt = "2026-12-01" }, want: "has not happened yet"},
		{name: "too old", edit: func(d *Document) { d.Source.RetrievedAt = "2025-01-01" }, want: "the record is 638 days old and the window is 180: the Knowledge Graph API is in beta"},
		{name: "a call missing", edit: func(d *Document) { d.Calls = d.Calls[1:] }, want: "orbit.status (default) is not recorded"},
		{name: "a call twice", edit: func(d *Document) { d.Calls = append(d.Calls, d.Calls[0]) }, want: "orbit.status (default) is recorded 2 times"},
		{name: "a call nothing makes", edit: func(d *Document) { d.Calls[0].Variant = "xml" }, want: "orbit.status (xml) is recorded and no generator run makes it"},
		{name: "an output with no package", edit: func(d *Document) { d.Calls[0].Output = "StatusOutput" }, want: `names no output type the audit can find ("StatusOutput")`},
		{name: "another route", edit: func(d *Document) { d.Calls[0].Request.Path = "/projects" }, want: `was sent to "/projects", which is neither an Orbit route nor GitLab's GraphQL endpoint`},
		{name: "a GraphQL call naming no operation", edit: func(d *Document) { d.Calls[0].Request.Path = GraphQLPath }, want: "names no operation"},
		{name: "an unrecorded call with no reason", edit: func(d *Document) {
			d.Calls = d.Calls[1:]
			d.Unrecorded = []Unrecorded{{Action: StatusAction, Variant: "default", Reason: " "}}
		}, want: "orbit.status (default) is listed as unrecorded with no reason"},
		{name: "an unrecorded call listed twice", edit: func(d *Document) {
			d.Calls = d.Calls[1:]
			d.Unrecorded = []Unrecorded{{Action: StatusAction, Variant: "default", Reason: "r"}, {Action: StatusAction, Variant: "default", Reason: "r"}}
		}, want: "orbit.status (default) is listed as unrecorded twice"},
		{name: "a call both recorded and unrecorded", edit: func(d *Document) {
			d.Unrecorded = []Unrecorded{{Action: StatusAction, Variant: "default", Reason: "r"}}
		}, want: "orbit.status (default) is both recorded and listed as unrecorded"},
		{name: "an unrecorded call nothing makes", edit: func(d *Document) {
			d.Unrecorded = []Unrecorded{{Action: StatusAction, Variant: "xml", Reason: "r"}}
		}, want: "orbit.status (xml) is listed as unrecorded and no generator run makes it"},
		{name: "a carried day that is no day", edit: func(d *Document) { d.Calls[0].RetrievedAt = "last week" }, want: `orbit.status (default) says it was answered on "last week", which is not a day`},
		{name: "a carried day after the record", edit: func(d *Document) { d.Calls[0].RetrievedAt = "2026-09-28" }, want: "after the record itself (" + recordDay + ")"},
		{name: "a carried day too old", edit: func(d *Document) { d.Calls[0].RetrievedAt = "2025-01-01" }, want: "orbit.status (default), carried: the record is 638 days old"},
		{name: "a refusal", edit: func(d *Document) { d.Calls[0].Response.Status = 406 }, want: "was answered 406"},
		{name: "no body", edit: func(d *Document) { d.Calls[0].Response.Keys = d.Calls[0].Response.Keys[1:2] }, want: "records no body ($)"},
		{name: "a value as a key", edit: func(d *Document) { d.Calls[0].Response.Keys[1].Path = "plens1/kg" }, want: `whose segment "plens1/kg" is not a key name`},
		{name: "an orphan", edit: func(d *Document) { d.Calls[0].Response.Keys = slices.Delete(d.Calls[0].Response.Keys, 2, 3) }, want: `records "system.components[]" and not its parent "system.components"`},
		{name: "below verbatim", edit: func(d *Document) { d.Calls[0].Response.Keys[1].Verbatim = true }, want: `records "system.components" below "system", which is verbatim`},
		{name: "no kind", edit: func(d *Document) { d.Calls[0].Response.Keys[4].Kinds = nil }, want: `records "system.components[].name" with no kind`},
		{name: "not a kind", edit: func(d *Document) { d.Calls[0].Response.Keys[4].Kinds = []string{"integer"} }, want: `as "integer", which is not a kind`},
		{name: "a freeze with no reason", edit: func(d *Document) { d.Freeze = &Freeze{Issue: 1589} }, want: "the record's freeze names no reason"},
		{name: "a freeze with no issue", edit: func(d *Document) { d.Freeze = &Freeze{Reason: "Orbit cannot be reached"} }, want: "the record's freeze names no tracking issue"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := wholeRecord()
			tc.edit(&doc)
			problems := Problems(doc, judgedOn)
			if !slices.ContainsFunc(problems, func(p string) bool { return strings.Contains(p, tc.want) }) {
				t.Errorf("Problems() = %q, want one saying %q", problems, tc.want)
			}
		})
	}
}

// TestProblems_ARecordWithNoDay_BlamesNoCarriedCall verifies that a record
// whose own day is not a date is the one problem named: a call carried from a
// good day is not said to be later than a day nobody can read.
func TestProblems_ARecordWithNoDay_BlamesNoCarriedCall(t *testing.T) {
	doc := wholeRecord()
	doc.Source.RetrievedAt = "yesterday"
	doc.Calls[0].RetrievedAt = recordDay
	problems := Problems(doc, judgedOn)
	if len(problems) != 1 || !strings.Contains(problems[0], `taken on "yesterday", which is not a date`) {
		t.Errorf("Problems() = %q, want the record's own day alone", problems)
	}
}

// TestProblems_AWellFormedFreeze_HasNone verifies that a freeze naming both a
// reason and a tracking issue adds no problem: a frozen record is whole.
func TestProblems_AWellFormedFreeze_HasNone(t *testing.T) {
	doc := wholeRecord()
	doc.Freeze = &Freeze{Reason: "Orbit cannot be reached to re-record", Issue: 1589}
	if problems := Problems(doc, judgedOn); len(problems) != 0 {
		t.Errorf("Problems() = %q, want none for a well-formed freeze", problems)
	}
}

// TestProblems_ABadSegment_IsNamedOncePerPath verifies a path with several
// bad segments is reported once, at its first, rather than once per segment.
func TestProblems_ABadSegment_IsNamedOncePerPath(t *testing.T) {
	doc := wholeRecord()
	doc.Calls[0].Response.Keys = append(doc.Calls[0].Response.Keys, Key{Path: "system.$a.$b", Kinds: []string{KindString}})
	count := 0
	for _, problem := range Problems(doc, judgedOn) {
		if strings.Contains(problem, "is not a key name") {
			count++
			if !strings.Contains(problem, `segment "$a"`) {
				t.Errorf("problem = %q, want the first bad segment", problem)
			}
		}
	}
	if count != 1 {
		t.Errorf("bad-segment problems = %d, want 1", count)
	}
}

// TestDiff_NamesEveryChangeToTheKeyTree verifies the lines the generator prints
// when a recording differs from the committed record: a call added or
// dropped, a key added or dropped, kinds changed and a verbatim flag flipped,
// and nothing for provenance or kinds merely listed in another order.
func TestDiff_NamesEveryChangeToTheKeyTree(t *testing.T) {
	before := Document{Source: Source{OrbitVersion: "0.129.0"}, Calls: []Call{
		{Action: "orbit.status", Variant: "raw", Response: Response{Keys: []Key{
			{Path: Root, Kinds: []string{KindObject}},
			{Path: "gone", Kinds: []string{KindString}},
			{Path: "kind", Kinds: []string{KindString}},
			{Path: "flag", Kinds: []string{KindObject}},
			{Path: "same", Kinds: []string{KindString, KindNull}},
		}}},
		{Action: "orbit.dsl", Variant: "llm"},
	}}
	after := Document{Source: Source{OrbitVersion: "0.130.0"}, Calls: []Call{
		{Action: "orbit.status", Variant: "raw", Response: Response{Keys: []Key{
			{Path: Root, Kinds: []string{KindObject}},
			{Path: "new", Kinds: []string{KindNumber, KindNull}},
			{Path: "kind", Kinds: []string{KindNumber}},
			{Path: "flag", Kinds: []string{KindObject}, Verbatim: true},
			{Path: "same", Kinds: []string{KindNull, KindString}},
		}}},
		{Action: "orbit.tools", Variant: "default"},
	}}
	want := []string{
		"+ orbit.status (raw): new number|null",
		"+ orbit.tools (default): a call the previous record did not hold",
		"- orbit.dsl (llm): a call this recording did not make",
		"- orbit.status (raw): gone string",
		"~ orbit.status (raw): flag verbatim false -> true",
		"~ orbit.status (raw): kind string -> number",
	}
	if got := Diff(before, after); !slices.Equal(got, want) {
		t.Errorf("Diff() =\n%q\nwant\n%q", got, want)
	}
	if got := Diff(before, before); got != nil {
		t.Errorf("Diff() of a record with itself = %q, want nil", got)
	}
}

// TestDiff_AChangedQueryGrammar_IsTheOneProvenanceChangeReported verifies the
// drift alarm issue 1031 asked for, held to the GQL grammar since issue 1414:
// a record taken against a query grammar GitLab.com published differently is
// reported, while a new Orbit version or day alone is not. orbit.query teaches
// a model that language, so a change to it is a change somebody has to read
// its guidance against before the record is committed.
func TestDiff_AChangedQueryGrammar_IsTheOneProvenanceChangeReported(t *testing.T) {
	committed := Source{OrbitVersion: "0.135.0", QueryGrammar: queryGrammar, RetrievedAt: "2026-10-01"}
	cases := []struct {
		name  string
		after Source
		want  []string
	}{
		{
			name:  "a grammar published differently",
			after: Source{OrbitVersion: "0.137.0", QueryGrammar: laterGrammar, RetrievedAt: recordDay},
			want:  []string{"~ query grammar: " + queryGrammar + " -> " + laterGrammar + ": read orbit.query's guidance against it"},
		},
		{
			name:  "a new Orbit version and day alone",
			after: Source{OrbitVersion: "0.137.0", QueryGrammar: queryGrammar, RetrievedAt: recordDay},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Diff(Document{Source: committed}, Document{Source: tc.after}); !slices.Equal(got, tc.want) {
				t.Errorf("Diff() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGrammarStamp_NamesWhatGitLabPublishesTheLanguageAs verifies the stamp a
// record names the query grammar by: a SHA-256 of the grammar's description
// and the JSON Schema of the query command's input, the same for the same
// grammar whatever order its keys were decoded in, different when either part
// changes or a character moves from one part to the other, and empty when
// there is no description, which [Problems] then refuses rather than stamping
// a grammar GitLab never described.
func TestGrammarStamp_NamesWhatGitLabPublishesTheLanguageAs(t *testing.T) {
	parameters := map[string]any{"type": "object", "required": []any{"query"}}
	reordered := map[string]any{"required": []any{"query"}, "type": "object"}
	stamp := GrammarStamp("MATCH ... RETURN", parameters)

	if !strings.HasPrefix(stamp, "sha256:") || len(stamp) != len("sha256:")+64 {
		t.Fatalf("GrammarStamp() = %q, want sha256: and 64 hex digits", stamp)
	}
	doc := wholeRecord()
	doc.Source.QueryGrammar = stamp
	if problems := Problems(doc, judgedOn); len(problems) != 0 {
		t.Errorf("Problems() of a record stamped %q = %q, want none", stamp, problems)
	}
	if again := GrammarStamp("MATCH ... RETURN", reordered); again != stamp {
		t.Errorf("GrammarStamp() of the same grammar = %q, want %q", again, stamp)
	}
	differ := []struct {
		name        string
		description string
		parameters  any
	}{
		{name: "another description", description: "MATCH ... RETURN ... LIMIT", parameters: parameters},
		{name: "another input schema", description: "MATCH ... RETURN", parameters: map[string]any{"type": "object"}},
		{name: "no input schema", description: "MATCH ... RETURN", parameters: nil},
		{name: "a character moved across the boundary", description: "MATCH ... RETURN{", parameters: nil},
	}
	for _, tc := range differ {
		t.Run(tc.name, func(t *testing.T) {
			if got := GrammarStamp(tc.description, tc.parameters); got == stamp || got == "" {
				t.Errorf("GrammarStamp() = %q, want a stamp other than %q", got, stamp)
			}
		})
	}
	if got := GrammarStamp("", parameters); got != "" {
		t.Errorf("GrammarStamp() with no description = %q, want none", got)
	}
}
