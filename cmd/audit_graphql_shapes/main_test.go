// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/graphqldocs"
	_ "github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/serialtypecheck" // serial type-checking under -race, golang/go#81122
)

// backtick stands in for a backtick inside a fixture source, which is itself
// written as a raw string literal and so cannot contain one.
const backtick = "@@"

// gqlPackage stands in for client-go. The audit matches the request type by
// name, so a fixture module needs no dependency to be seen, and a throwaway
// module in a temporary directory is type-checked with nothing fetched.
const gqlPackage = `package gql

type GraphQLQuery struct {
	Query     string
	Variables map[string]any
}

type Service struct{}

func (Service) Do(query GraphQLQuery, response any, options ...func()) (int, error) { return 0, nil }
`

// testSchema is the schema the fixtures are judged by: one field per scalar
// class and per shape the judge distinguishes, and nothing else.
const testSchema = `
scalar Time
scalar BigInt
scalar JSON
scalar Duration
scalar Mystery
scalar VulnerabilityID

enum Severity { HIGH LOW }

interface Node { id: ID! }

type Query {
  project(fullPath: ID!): Project
  node: Node
  vulnerability(id: VulnerabilityID!): Vulnerability
}

type Project {
  id: ID!
  gid: VulnerabilityID!
  name: String!
  stars: Int!
  score: Float!
  archived: Boolean!
  createdAt: Time!
  size: BigInt!
  sizes: [BigInt!]
  meta: JSON!
  runtime: Duration!
  severity: Severity!
  labels: [Label!]!
  mystery: Mystery
  pipeline: Pipeline
}

type Label { title: String! }
type Pipeline { id: ID! }
type Vulnerability implements Node { id: ID! title: String! }

type Mutation {
  createNote(input: NoteInput!): NotePayload
  updateNote(input: NoteInput!): NotePayload
}
input NoteInput { body: String! }
type NotePayload { note: Note errors: [String!]! }
type Note { id: ID! body: String! }

type Subscription { ping: String! }
`

// fixtureModule writes a throwaway module holding the stand-in gql package
// and one package per entry, and returns its root. An entry's name is the
// package's directory, which may be nested, and its file is named after the
// last element. A source's "@@" is a backtick.
func fixtureModule(t *testing.T, packages map[string]string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module fixture\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatalf("prepare the fixture: %v", err)
	}
	sources := map[string]string{"gql": gqlPackage}
	for name, source := range packages {
		sources[name] = strings.ReplaceAll(source, backtick, "`")
	}
	for name, source := range sources {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatalf("prepare the fixture: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, path.Base(name)+".go"), []byte(source), 0o600); err != nil {
			t.Fatalf("prepare the fixture: %v", err)
		}
	}
	return root
}

// schemaFile writes an SDL where -schema can read it.
func schemaFile(t *testing.T, sdl string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "schema.graphql")
	if err := os.WriteFile(file, []byte(sdl), 0o600); err != nil {
		t.Fatalf("write the schema: %v", err)
	}
	return file
}

// walkDeadline bounds one run of the audit over a fixture module. Every
// fixture here is walked in well under a second, so a run still going at the
// deadline is a walk that does not end, and a gate that hangs reports nothing.
const walkDeadline = time.Minute

// runFixture runs the audit over a fixture module against the test schema
// and returns the exit status with both streams, failing the test when the
// run has not finished within walkDeadline.
func runFixture(t *testing.T, packages map[string]string, verbose bool) (int, string, string) {
	t.Helper()
	cfg := auditRun{
		dir:        fixtureModule(t, packages),
		patterns:   []string{"./..."},
		verbose:    verbose,
		schemaPath: schemaFile(t, testSchema),
	}
	var out, errOut bytes.Buffer
	done := make(chan int, 1)
	go func() { done <- run(cfg, &out, &errOut) }()
	select {
	case status := <-done:
		return status, out.String(), errOut.String()
	case <-time.After(walkDeadline):
		t.Fatalf("run() has not finished after %s over a fixture it walks in well under a second, so the walk does not end", walkDeadline)
		return 0, "", ""
	}
}

// soundFixture is every shape the audit accepts, written the way the
// repository writes them: a document assembled from a shared fragment, a
// request assigned to a local first, a document chosen between two constants,
// a document written inline, a fragment spread, an inline fragment on an
// interface, an alias, a field matched case-insensitively, an embedded struct
// and a pointer to one, a json "-" and an unexported field, a type that
// unmarshals itself, one that reads text, a BigInt read into an int64 under
// ",string", an array, a type alias, a map for the data, a subscription, and
// one field the document selects that nothing reads.
const soundFixture = `package sound

import (
	"time"

	"fixture/gql"
)

const projectFields = @@
    id
    gid
    name
@@

const getProject = @@
query($path: ID!) {
  project(fullPath: $path) {@@ + projectFields + @@
    stars
    score
    archived
    createdAt
    size
    meta
    runtime
    severity
    labels { title }
    pipeline { id }
    ... on Project { pipeline { id } }
    __typename
  }
}
@@

const spread = @@
query { project(fullPath: "x") { ...Bits } }
fragment Bits on Project { id NAME: name labels { title } }
@@

const onNode = @@
query { node { id ... on Vulnerability { title } } }
@@

const aliased = @@
query { p: project(fullPath: "x") { id } }
@@

const unread = @@
query { project(fullPath: "x") { id name } }
@@

const ping = @@
subscription { ping }
@@

type tag string

func (t *tag) UnmarshalText(text []byte) error { *t = tag(text); return nil }

type text = string

type flags int

type identity struct {
	ID string @@json:"id"@@
}

type named = struct {
	Name tag @@json:"name"@@
}

type label struct {
	Title string @@json:"title"@@
}

type projectNode struct {
	identity
	*named
	flags
	ID        string          @@json:"id"@@
	GID       string          @@json:"gid"@@
	Stars     int             @@json:"stars"@@
	Score     float64         @@json:"score"@@
	Archived  bool            @@json:"archived"@@
	CreatedAt time.Time       @@json:"createdAt"@@
	Size      int64           @@json:"size,string"@@
	Meta      map[string]any  @@json:"meta"@@
	Runtime   float32         @@json:"runtime"@@
	Severity  severity        @@json:"severity"@@
	Labels    []label         @@json:"labels"@@
	Pipeline  *struct {
		ID string @@json:"id"@@
	} @@json:"pipeline"@@
	Typename text   @@json:"__typename"@@
	Ignored  string @@json:"-"@@
	hidden   string
}

type severity string

type projectResponse struct {
	Data struct {
		Project *projectNode @@json:"project"@@
	} @@json:"data"@@
	Errors []struct{ Message string } @@json:"errors"@@
}

func direct(service gql.Service) {
	var resp projectResponse
	_, _ = service.Do(gql.GraphQLQuery{Query: getProject, Variables: map[string]any{"path": "x"}}, &resp)
}

func viaLocal(service gql.Service) {
	query := gql.GraphQLQuery{Query: getProject}
	var resp projectResponse
	_, _ = service.Do(query, &resp)
}

func viaVar(service gql.Service) {
	var query = gql.GraphQLQuery{Query: getProject}
	var resp projectResponse
	_, _ = service.Do(query, &resp)
}

func chosen(service gql.Service, second bool) {
	doc := aliased
	if second {
		doc = unread
	}
	var resp struct {
		Data map[string]*identity @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: doc}, &resp)
}

func inline(service gql.Service) {
	var resp struct {
		Data map[string]*identity @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: "query { project(fullPath: \"x\") { id } }"}, &resp)
}

func spreadAndNode(service gql.Service) {
	var withSpread struct {
		Data struct {
			Project struct {
				ID     string   @@json:"id"@@
				Name   string   @@json:"name"@@
				Labels [4]label @@json:"labels"@@
			} @@json:"project"@@
		} @@json:"data"@@
	}
	var withNode struct {
		Data struct {
			Node struct {
				ID    string @@json:"id"@@
				Title string @@json:"title"@@
			} @@json:"node"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: spread}, &withSpread); _, _ = service.Do(gql.GraphQLQuery{Query: onNode}, &withNode)
}

func asMap(service gql.Service) {
	var resp struct {
		Data map[string]any @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: ping}, &resp)
}
`

// wrappedFixture is every hand-over shape: a parameter, a field of a struct
// parameter, a generic wrapper, a generic wrapper called by another generic
// wrapper with two parameters instantiated explicitly, the same generic
// wrapper instantiated by a plain function that hands its own document on, a
// call through parentheses, a call through a function value (which is not
// followed), a call of a method with no package, a method sharing a wrapper's
// name (which is not the wrapper), an exported wrapper another package calls
// through its selector, and a wrapper that is a method of a generic type,
// called on an instance and from a method whose receiver names its type
// parameter differently.
const wrappedFixture = `package wrapped

import (
	"errors"

	"fixture/gql"
)

const createNote = @@
mutation { createNote(input: {body: "x"}) { note { id body } errors } }
@@

const updateNote = @@
mutation { updateNote(input: {body: "x"}) { note { id body } errors } }
@@

const getProject = @@
query { project(fullPath: "x") { id name } }
@@

type note struct {
	ID   string @@json:"id"@@
	Body string @@json:"body"@@
}

type mutation struct {
	Query string
	Key   string
}

type payload[N any] struct {
	Note   *N       @@json:"note"@@
	Errors []string @@json:"errors"@@
}

func SendExported(service gql.Service, query string) { sendDoc(service, query) }

func sendDoc(service gql.Service, query string) {
	var resp struct {
		Data map[string]payload[note] @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func exec[N any](service gql.Service, m mutation) *N {
	var resp struct {
		Data map[string]payload[N] @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: m.Query}, &resp)
	return resp.Data[m.Key].Note
}

func decode[N any, E any](service gql.Service, query string) {
	var resp struct {
		Data struct {
			Project *N @@json:"project"@@
		} @@json:"data"@@
		Errors []E @@json:"errors"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func listAs[N any](service gql.Service, query string) {
	decode[N, string](service, query)
}

func sendProject(service gql.Service, query string) {
	decode[projectNode, string](service, query)
}

type projectNode struct {
	ID   string @@json:"id"@@
	Name string @@json:"name"@@
}

type relay struct{}

func (relay) sendDoc(service gql.Service, query string) {}

func callers(service gql.Service) {
	sendDoc(service, createNote)
	(sendDoc)(service, updateNote)
	f := sendDoc
	f(service, createNote)
	_ = exec[note](service, mutation{Query: createNote, Key: "createNote"})
	listAs[projectNode](service, getProject)
	sendProject(service, getProject)
	relay{}.sendDoc(service, errors.New("x").Error())
	func() {}()
	_ = errors.New("x").Error()
}

type client[T any] struct {
	service gql.Service
}

func (c *client[T]) sendNote(query string) {
	var resp struct {
		Data map[string]payload[note] @@json:"data"@@
	}
	_, _ = c.service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func (c *client[U]) resend() {
	c.sendNote(updateNote)
}

func viaClient(service gql.Service) {
	c := &client[int]{service: service}
	c.sendNote(createNote)
	c.resend()
}
`

// callerFixture calls the wrapped package's wrapper through a selector, from
// another package, so the walk over callers crosses a package boundary.
const callerFixture = `package caller

import (
	"fixture/gql"
	"fixture/wrapped"
)

const updateNote = @@
mutation { updateNote(input: {body: "y"}) { note { id body } errors } }
@@

func call(service gql.Service) {
	wrapped.SendExported(service, updateNote)
}
`

// TestRun_FixtureWhereEveryDecoderAgrees_PassesAndListsUnderVerbose verifies
// the passing shape end to end: every accepted way of handing a document to a
// call is paired and judged, the summary names the schema, and -v lists the
// pairings with the one selection nothing reads marked rather than failed.
//
// Three of those ways are wrong only in a way a clean run shows. A method that
// shares a wrapper's name is not the wrapper, and reading its call as one
// hands the wrapper a document built at run time, which fails a tree that is
// sound. A wrapper that is a method of a generic type is the same wrapper at
// every instance it is called on, so its calls are paired rather than passed
// over, which would leave the wrapper with nothing calling it. And a generic
// decoder whose document passes through a plain function on its way out keeps
// the type its instantiation named, or the decoder is left unjudged with only
// a note to say so.
func TestRun_FixtureWhereEveryDecoderAgrees_PassesAndListsUnderVerbose(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"sound": soundFixture, "wrapped": wrappedFixture, "caller": callerFixture}, true)

	if status != 0 {
		t.Fatalf("run() = %d, want 0; stderr:\n%s\nstdout:\n%s", status, errOut, out)
	}
	if errOut != "" {
		t.Errorf("run() wrote to stderr on a clean tree:\n%s", errOut)
	}
	if strings.Contains(out, "typed by a parameter no caller binds") {
		t.Errorf("run() left a decoder unjudged although every caller binds it:\n%s", out)
	}
	for _, want := range []string{
		"    ok  fixture/sound getProject (sound/sound.go:",
		"    ok  fixture/sound an inline document (sound/sound.go:",
		"    ok  fixture/wrapped createNote (wrapped/wrapped.go:",
		", handed over at wrapped/wrapped.go:",
		// A document handed over from another package is judged where it is
		// sent, so the pairing names the wrapper's package and the send, and
		// the caller's package only through where it was handed over.
		"    ok  fixture/wrapped updateNote (wrapped/wrapped.go:42, handed over at caller/caller.go:13)\n",
		// A method of a generic type is called on an instance of it, which
		// names its type arguments where the declaration names its type
		// parameters, and both calls are calls of the one wrapper.
		"    ok  fixture/wrapped createNote (wrapped/wrapped.go:101, handed over at wrapped/wrapped.go:110)\n",
		"    ok  fixture/wrapped updateNote (wrapped/wrapped.go:101, handed over at wrapped/wrapped.go:105)\n",
		"fixture/sound unread (sound/sound.go:",
		"    ~ data.project.name: selected and never decoded",
		"pairing(s) agree with their documents, 1 selection(s) nothing reads (",
		"types from ",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(out, want) {
				t.Errorf("run() stdout lacks %q:\n%s", want, out)
			}
		})
	}
}

// brokenFixture is one of every disagreement the judge reports, plus one
// selection nothing reads so a failing block shows its notes under -v.
const brokenFixture = `package broken

import (
	"fmt"

	"fixture/gql"
)

const listBroken = @@
query($path: ID!) {
  project(fullPath: $path) {
    name
    stars
    score
    archived
    severity
    labels { title }
    pipeline { id }
    size
    mystery
    meta
  }
}
@@

type shape struct {
	Name     fmt.Stringer   @@json:"name"@@
	Stars    string         @@json:"stars"@@
	Score    int            @@json:"score"@@
	Archived string         @@json:"archived"@@
	Severity int            @@json:"severity"@@
	Labels   struct{}       @@json:"labels"@@
	Pipeline map[int]string @@json:"pipeline"@@
	Size     int64          @@json:"size"@@
	Mystery  string         @@json:"mystery"@@
	Extra    string         @@json:"extra"@@
}

func kinds(service gql.Service) {
	var resp struct {
		Data struct {
			Project string @@json:"project"@@
		} @@json:"data"@@
	}
	var shaped struct {
		Data struct {
			Project *shape @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: listBroken}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: listBroken}, &shaped)
}
`

// TestRun_FixtureWhereDecodersDisagree_NamesEveryDisagreementAndFails
// verifies that each kind of disagreement is reported with the response path
// it is about, under the pairing it belongs to, and fails the run.
func TestRun_FixtureWhereDecodersDisagree_NamesEveryDisagreementAndFails(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"broken": brokenFixture}, true)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
	if out != "" {
		t.Errorf("run() wrote to stdout with nothing clean to list:\n%s", out)
	}
	for _, want := range []string{
		"fixture/broken listBroken (broken/broken.go:",
		"    - data.project: Project is an object and is decoded into string",
		"    - data.project.name: String! is sent as a JSON string and is decoded into fmt.Stringer",
		"    - data.project.stars: Int! is sent as a JSON integer and is decoded into string",
		"    - data.project.score: Float! is sent as a JSON number that may carry a fraction and is decoded into int",
		"    - data.project.archived: Boolean! is sent as a JSON boolean and is decoded into string",
		"    - data.project.severity: Severity! is sent as a JSON string and is decoded into int",
		"    - data.project.labels: [Label!]! is a list and is decoded into struct{}, which is not a slice",
		"    - data.project.pipeline: Pipeline is an object and is decoded into map[int]string, whose keys are not strings",
		"    - data.project.size: BigInt! is sent as a JSON string and is decoded into int64",
		"    - data.project.mystery: Mystery is a scalar this audit has no serialization for",
		"    - data.project.extra: decoded from a field the document never selects, so it is always empty",
		"    ~ data.project.meta: selected and never decoded",
		"audit_graphql_shapes: 11 disagreement(s) in 2 pairing(s), 0 unpaired or unreadable, 0 stale declaration(s) (",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(errOut, want) {
				t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
			}
		})
	}
}

// unpairedFixture is every way a call can fail to be paired with a document,
// each of which is a failure rather than a silence, plus a document nothing
// sends and a decoder typed by a parameter nothing binds.
const unpairedFixture = `package unpaired

import (
	"fmt"
	"strings"

	"fixture/gql"
)

const nobody = @@
query { project(fullPath: "x") { id name } }
@@

const sent = @@
query { project(fullPath: "x") { id } }
@@

const refused = @@
query { project(fullPath: "x") { nonexistent } }
@@

const viaField = @@
query { project(fullPath: "x") { name } }
@@

var runtimeDoc = strings.Repeat("query { project(fullPath: \"x\") { id } }", 1)

type mutation struct {
	Query string
	Key   string
}

type other struct{}

func (other) Do(a, b int) {}

type response struct {
	Data struct {
		Project *struct {
			ID string @@json:"id"@@
		} @@json:"project"@@
	} @@json:"data"@@
}

func build() gql.GraphQLQuery { return gql.GraphQLQuery{} }

func two() (string, int) { return "", 0 }

func pair() (gql.Service, string) { return gql.Service{}, "" }

func shapes(service gql.Service) {
	var resp response
	var plain string
	var noData struct {
		Errors []string @@json:"errors"@@
	}
	m := mutation{Query: viaField}
	doc, _ := two()
	fromCall := build()
	other{}.Do(1, 2)
	_, _ = service.Do(gql.GraphQLQuery{Query: refused}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: fmt.Sprintf("query { %s }", "x")}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: m.Query}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: doc}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: runtimeDoc}, &resp)
	_, _ = service.Do(build(), &resp)
	_, _ = service.Do(fromCall, &resp)
	_, _ = service.Do(gql.GraphQLQuery{sent, nil}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Variables: nil}, &resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: sent}, resp)
	_, _ = service.Do(gql.GraphQLQuery{Query: sent}, &plain)
	_, _ = service.Do(gql.GraphQLQuery{Query: sent}, &noData)
}

func wrapDoc(service gql.Service, query string) {
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func wrapField(service gql.Service, m mutation) {
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: m.Query}, &resp)
}

func lonely(service gql.Service, query string) {
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func loop(service gql.Service, query string) {
	loop(service, query)
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func unbound[N any](service gql.Service) {
	var resp struct {
		Data struct {
			Project *N @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: sent}, &resp)
}

func handovers(service gql.Service) {
	m := mutation{Query: viaField}
	wrapDoc(service, fmt.Sprint("x"))
	wrapDoc(pair())
	wrapField(service, m)
	wrapField(service, mutation{Key: "k"})
}

func WrapExported(service gql.Service, query string) {
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}
`

// handingFixture calls the unpaired package's exported wrapper from another
// package in each way that cannot be paired, so the package a problem names
// is not the one the wrapper lives in: a document built at run time, too few
// arguments, and a document that circles through a function of its own.
const handingFixture = `package handing

import (
	"fmt"

	"fixture/gql"
	"fixture/unpaired"
)

func serviceAndDoc() (gql.Service, string) { return gql.Service{}, "" }

func relay(service gql.Service, query string) {
	relay(service, query)
	unpaired.WrapExported(service, query)
}

func hand(service gql.Service) {
	unpaired.WrapExported(service, fmt.Sprint("y"))
	unpaired.WrapExported(serviceAndDoc())
}
`

// TestRun_FixtureWithUnpairableCalls_ReportsEachAndFails verifies that every
// call the audit cannot pair, every document it cannot find a call for, and
// every wrapper nothing completes is a line on stderr with its reason, that a
// decoder typed by a parameter nothing binds is noted rather than judged, and
// that the run fails on the unpaired alone.
//
// Each line is compared from its start, because the package and the position
// are what a reader opens and both are straight assignments nothing checks:
// a message printed in the package's place, a wrapper's send named where the
// call handing it a document belongs, or a problem at a caller in another
// package filed under the wrapper's, all still carry the message. The line is
// the one the problem is about, which for a hand-over is the call that made
// it and not the send it never reached.
func TestRun_FixtureWithUnpairableCalls_ReportsEachAndFails(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"unpaired": unpairedFixture, "handing": handingFixture}, true)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stderr:\n%s", status, errOut)
	}
	for _, want := range []string{
		"\nfixture/unpaired (unpaired/unpaired.go:61): refused is a document the schema refuses, which make check-graphql-documents reports",
		"\nfixture/unpaired (unpaired/unpaired.go:62): an inline document is a document the schema refuses, which make check-graphql-documents reports",
		"\nfixture/unpaired (unpaired/unpaired.go:63): the document is built at run time, from m.Query,",
		"\nfixture/unpaired (unpaired/unpaired.go:64): the document is built at run time, from two(),",
		"\nfixture/unpaired (unpaired/unpaired.go:65): the document is built at run time, from runtimeDoc,",
		"\nfixture/unpaired (unpaired/unpaired.go:66): the request is not a GraphQLQuery literal written at the call or assigned to the variable the call names",
		"\nfixture/unpaired (unpaired/unpaired.go:69): the request literal sets no Query field by name",
		"\nfixture/unpaired (unpaired/unpaired.go:70): the decode target is not a pointer, so nothing GitLab answers can be written into it",
		"    - data: the decode target is string, not a struct with a data field",
		"    - data: the decode target has no data field, so everything GitLab answers is dropped",
		"\nfixture/unpaired (unpaired/unpaired.go:107): hands wrapDoc its document here, and the document is built at run time, from fmt.Sprint(",
		"\nfixture/unpaired (unpaired/unpaired.go:108): calls wrapDoc with fewer arguments than the parameter its document arrives through",
		"\nfixture/unpaired (unpaired/unpaired.go:109): hands wrapField a m that is not a literal written at the call, so its Query field cannot be read",
		"\nfixture/unpaired (unpaired/unpaired.go:110): hands wrapField a literal that sets no Query field by name",
		"\nfixture/unpaired (unpaired/unpaired.go:87): lonely receives its document through a parameter and nothing calls it, so no document reaches this decoder",
		"\nfixture/unpaired (unpaired/unpaired.go:91): hands loop a document it received through a parameter of its own, 9 hand-overs deep, which is further than this audit follows",
		"\nfixture/unpaired (unpaired/unpaired.go:10): nobody is a document no send this audit can see carries, so its decoder is judged by nobody",
		"\nfixture/unpaired (unpaired/unpaired.go:22): viaField is a document no send this audit can see carries",
		"\nfixture/handing (handing/handing.go:13): hands relay a document it received through a parameter of its own, 9 hand-overs deep",
		"\nfixture/handing (handing/handing.go:18): hands WrapExported its document here, and the document is built at run time, from fmt.Sprint(\"y\")",
		"\nfixture/handing (handing/handing.go:19): calls WrapExported with fewer arguments than the parameter its document arrives through",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(errOut, want) {
				t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
			}
		})
	}
	if !strings.Contains(out, "    ~ data.project: typed by a parameter no caller binds, so it is left unjudged") {
		t.Errorf("run() stdout lacks the unbound-parameter note:\n%s", out)
	}
}

// TestRun_FixtureWithNoSend_FailsRatherThanPassingOnNothing verifies that an
// audit that found nothing to judge is reported as broken, not satisfied.
func TestRun_FixtureWithNoSend_FailsRatherThanPassingOnNothing(t *testing.T) {
	status, _, errOut := runFixture(t, map[string]string{"quiet": "package quiet\n\nfunc nothing() {}\n"}, false)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stderr:\n%s", status, errOut)
	}
	if !strings.Contains(errOut, "found no send to judge under ./...") {
		t.Errorf("run() stderr = %q, want the empty-run refusal", errOut)
	}
}

// pinnedFixture selects real GitLab types, so the default run, the one CI
// makes, is exercised against the pinned schema. Its title field carries no
// tag, so it is matched by name the way encoding/json matches it.
const pinnedFixture = `package pinned

import "fixture/gql"

const getVulnerability = @@
query($id: VulnerabilityID!) {
  vulnerability(id: $id) {
    id
    title
  }
}
@@

func get(service gql.Service) {
	var resp struct {
		Data struct {
			Vulnerability struct {
				ID    string @@json:"id"@@
				Title string
			} @@json:"vulnerability"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: getVulnerability}, &resp)
}
`

// TestRun_WithoutASchemaFlag_JudgesByThePin verifies the default: the pinned
// schema judges, and the summary names its provenance.
func TestRun_WithoutASchemaFlag_JudgesByThePin(t *testing.T) {
	var out, errOut bytes.Buffer
	status := run(auditRun{dir: fixtureModule(t, map[string]string{"pinned": pinnedFixture}), patterns: []string{"./..."}}, &out, &errOut)

	if status != 0 {
		t.Fatalf("run() = %d, want 0; stderr:\n%s", status, errOut.String())
	}
	if !strings.Contains(out.String(), "1 pairing(s) agree with their documents, 0 selection(s) nothing reads (") ||
		!strings.Contains(out.String(), "retrieved ") {
		t.Errorf("run() stdout = %q, want the summary naming the pin", out.String())
	}
}

// TestRun_WhenTheRunCannotStart_SaysWhyAndFails verifies each way a run ends
// before judging anything: a schema that cannot be read or parsed, and a
// tree that cannot be loaded.
func TestRun_WhenTheRunCannotStart_SaysWhyAndFails(t *testing.T) {
	cases := []struct {
		name string
		cfg  auditRun
		want string
	}{
		{
			name: "a schema file that does not exist",
			cfg:  auditRun{dir: ".", patterns: []string{"./..."}, schemaPath: filepath.Join(t.TempDir(), "missing.graphql")},
			want: "read the schema to judge against",
		},
		{
			name: "a schema file that does not parse",
			cfg:  auditRun{dir: ".", patterns: []string{"./..."}, schemaPath: schemaFile(t, "type {")},
			want: "parse the schema",
		},
		{
			name: "a directory that is not a module",
			cfg:  auditRun{dir: filepath.Join(t.TempDir(), "nowhere"), patterns: []string{"./..."}, schemaPath: schemaFile(t, testSchema)},
			want: "load packages",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			status := run(testCase.cfg, &out, &errOut)

			if status != 1 {
				t.Errorf("run() = %d, want 1", status)
			}
			if !strings.Contains(errOut.String(), testCase.want) {
				t.Errorf("run() stderr = %q, want it to name %q", errOut.String(), testCase.want)
			}
		})
	}
}

// TestRun_WhenTheDocumentInventoryCannotBeRead_Fails verifies the seam over
// the sibling audit's reader: its one failure is a tree it cannot read, which
// this run reports rather than judging on a list it does not have.
func TestRun_WhenTheDocumentInventoryCannotBeRead_Fails(t *testing.T) {
	original := collectDocuments
	collectDocuments = func(string, []string, map[string][]byte) ([]graphqldocs.Document, error) {
		return nil, errors.New("disk on fire")
	}
	t.Cleanup(func() { collectDocuments = original })

	status, _, errOut := runFixture(t, map[string]string{"pinned": pinnedFixture}, false)

	if status != 1 {
		t.Errorf("run() = %d, want 1", status)
	}
	if !strings.Contains(errOut, "read the documents: disk on fire") {
		t.Errorf("run() stderr = %q, want the reader's failure", errOut)
	}
}

// TestRelative_PositionOutsideTheRoot_IsLeftAbsolute verifies that a position
// the root does not contain is printed as it is rather than as a path
// climbing out of the root.
func TestRelative_PositionOutsideTheRoot_IsLeftAbsolute(t *testing.T) {
	root := t.TempDir()
	inside := token.Position{Filename: filepath.Join(root, "a", "b.go"), Line: 3}
	outside := token.Position{Filename: filepath.Join(t.TempDir(), "c.go"), Line: 7}

	if got := relative(inside, root); got != "a/b.go:3" {
		t.Errorf("relative(inside) = %q, want a/b.go:3", got)
	}
	if got := relative(outside, root); got != outside.Filename+":7" {
		t.Errorf("relative(outside) = %q, want the absolute path", got)
	}
}

// TestAbsolute_WhenTheWorkingDirectoryIsGone_KeepsTheDirAsWritten verifies
// the fallback when the root cannot be made absolute, which is the one case
// filepath.Abs fails in: the working directory no longer exists.
//
// Only Linux can be made to fail that way. Windows refuses to remove a
// process's working directory, and macOS keeps answering getcwd from the
// path it remembers, so on both the premise cannot be set up and the case is
// skipped rather than reported as a defect in the operating system.
func TestAbsolute_WhenTheWorkingDirectoryIsGone_KeepsTheDirAsWritten(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o750); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Skipf("this platform will not remove the working directory, so filepath.Abs cannot be made to fail here: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("this platform's getcwd still answers after the working directory is removed, so filepath.Abs cannot fail here")
	}

	if got := absolute("."); got != "." {
		t.Errorf("absolute(.) = %q, want it left as written", got)
	}
}

// taggedFixture carries the shapes encoding/json treats as ordinary fields and
// a reader of Go reads as something else: an embedded struct given a json
// name, a map whose key type is not basic at all, a type that reads itself out
// of a string's text, the ",string" option on every kind of value GitLab
// sends, on a kind that ignores it, and on a list, where it is ignored too, and
// the same option on json.Number, the one string kind that reads a number, and
// on a type defined from it, which does not.
const taggedFixture = `package tagged

import (
	"encoding/json"

	"fixture/gql"
)

const getProject = @@
query { project(fullPath: "x") { id name stars } }
@@

const getQuoted = @@
query { project(fullPath: "x") { id name stars score archived severity size sizes runtime } }
@@

const getCounted = @@
query { project(fullPath: "x") { size stars severity counted: size } }
@@

type Identity struct {
	ID string @@json:"id"@@
}

type node struct {
	Identity @@json:"ident"@@
	Name     string @@json:"name"@@
	Stars    bool   @@json:"stars,string"@@
}

type title struct {
	Words []string
}

func (t *title) UnmarshalText(text []byte) error {
	t.Words = []string{string(text)}
	return nil
}

type quoted struct {
	ID       string     @@json:"id,string"@@
	Name     title      @@json:"name,string"@@
	Stars    int        @@json:"stars,string"@@
	Score    title      @@json:"score"@@
	Archived bool       @@json:"archived,string"@@
	Severity int        @@json:"severity,string"@@
	Size     *int64     @@json:"size,string"@@
	Sizes    []int64    @@json:"sizes,string"@@
	Runtime  complex128 @@json:"runtime,string"@@
}

type count json.Number

type counted struct {
	Size     json.Number @@json:"size,string"@@
	Stars    json.Number @@json:"stars,string"@@
	Severity json.Number @@json:"severity,string"@@
	Counted  count       @@json:"counted,string"@@
}

func send(service gql.Service) {
	var shaped struct {
		Data struct {
			Project *node @@json:"project"@@
		} @@json:"data"@@
	}
	var keyed struct {
		Data struct {
			Project map[[2]int]string @@json:"project"@@
		} @@json:"data"@@
	}
	var read struct {
		Data struct {
			Project *quoted @@json:"project"@@
		} @@json:"data"@@
	}
	var numbered struct {
		Data struct {
			Project *counted @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: getProject}, &shaped)
	_, _ = service.Do(gql.GraphQLQuery{Query: getProject}, &keyed)
	_, _ = service.Do(gql.GraphQLQuery{Query: getQuoted}, &read)
	_, _ = service.Do(gql.GraphQLQuery{Query: getCounted}, &numbered)
}
`

// TestRun_FixtureWhoseTagsChangeWhatADecoderReads_JudgesWhatEncodingJSONWouldDo
// verifies the readings a shape check has to get right because the Go source
// suggests the other answer.
//
// An embedded struct is promoted only while it is anonymous: give it a json
// name and encoding/json fills one field under that name, so the object's own
// id is decoded by nothing and a walk that promoted it anyway would call the
// document covered. A map key is judged by what it is rather than by whether
// it is a string once resolved: a key that is not a basic type cannot be a
// JSON object key either. A type with UnmarshalText reads a JSON string's text
// and nothing else, so it holds a string scalar and refuses a number.
//
// The ",string" option is a constraint as much as a permission. On a kind
// encoding/json honors it for, the decoder reads the field's own literal out
// of a JSON string, which is how a BigInt lands in an int64 on purpose, and
// refuses everything else GitLab sends: a bare number or boolean for not
// being quoted, an enum value for being a name, and a plain string for not
// being quoted twice. On a struct, a complex number or a list the option is
// ignored, and the value is judged as though it were not there. json.Number is
// a string kind that reads a number, so the option lets it take a BigInt's
// text as an integer kind does and refuses it the rest as an integer kind
// does; a type defined from it keeps its string kind and none of its methods,
// so it is a string field under the option like any other.
func TestRun_FixtureWhoseTagsChangeWhatADecoderReads_JudgesWhatEncodingJSONWouldDo(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"tagged": taggedFixture}, true)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
	const option = ` under a ",string" option, which reads only a number or a boolean written as a JSON string's text` + "\n"
	for _, want := range []string{
		"    - data.project.ident: decoded from a field the document never selects, so it is always empty\n",
		"    - data.project.stars: Int! is sent as a JSON integer and is decoded into bool" + option,
		"    - data.project: Project is an object and is decoded into map[[2]int]string, whose keys are not strings\n",
		"    ~ data.project.id: selected and never decoded\n",
		"    - data.project.id: ID! is sent as a JSON string and is decoded into string" + option,
		"    - data.project.stars: Int! is sent as a JSON integer and is decoded into int" + option,
		"    - data.project.score: Float! is sent as a JSON number that may carry a fraction and is decoded into tagged.title\n",
		"    - data.project.archived: Boolean! is sent as a JSON boolean and is decoded into bool" + option,
		"    - data.project.severity: Severity! is sent as a JSON string and is decoded into int" + option,
		"    - data.project.sizes[]: BigInt! is sent as a JSON string and is decoded into int64\n",
		"    - data.project.runtime: Duration! is sent as a JSON number that may carry a fraction and is decoded into complex128\n",
		"    - data.project.stars: Int! is sent as a JSON integer and is decoded into json.Number" + option,
		"    - data.project.severity: Severity! is sent as a JSON string and is decoded into json.Number" + option,
		"    - data.project.counted: BigInt! is sent as a JSON string and is decoded into tagged.count" + option,
		"audit_graphql_shapes: 13 disagreement(s) in 4 pairing(s), 0 unpaired or unreadable, 0 stale declaration(s) (",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(errOut, want) {
				t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
			}
		})
	}
	// A string scalar into a type that reads text, under an option its kind
	// ignores, and a BigInt quoted into a number, an integer kind or
	// json.Number alike, are what the decoder accepts, so none is a line of
	// the report at all.
	for _, accepted := range []string{"data.project.name:", "data.project.size:"} {
		t.Run(accepted, func(t *testing.T) {
			if strings.Contains(errOut, accepted) {
				t.Errorf("run() reports %q, which encoding/json decodes:\n%s", accepted, errOut)
			}
		})
	}
}

// receiverFixture is a decoder typed by the type parameter of a generic type
// its wrapper is a method of: called on an instance straight away, and through
// a sibling method whose receiver names the parameter differently and hands
// the document on. The type of the one field the document selects is written
// in place of STARS, and anything written in place of MORE is appended.
const receiverFixture = `package receiver

import "fixture/gql"

const getProject = @@
query { project(fullPath: "x") { stars } }
@@

type projectNode struct {
	Stars STARS @@json:"stars"@@
}

type client[T any] struct {
	service gql.Service
}

func (c *client[T]) fetch(query string) {
	var resp struct {
		Data struct {
			Project *T @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = c.service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func (c *client[U]) relay(query string) {
	c.fetch(query)
}

func get(service gql.Service) {
	(&client[projectNode]{service: service}).fetch(getProject)
	(&client[projectNode]{service: service}).relay(getProject)
}
MORE`

// unboundParameterSources leave a decoder's type parameter bound by no caller
// in the two ways a method can and the one way a generic function shares with
// it: a sibling method naming the document itself, so the parameter is bound
// to the sibling's own and the walk ends there, and a method or a function
// that retries with a document of its own, on its own receiver or under its
// own type parameter, which binds the parameter to itself.
const unboundParameterSources = `
func (c *client[U]) refresh() {
	c.fetch(getProject)
}

type retrier[T any] struct {
	service gql.Service
}

func (r *retrier[T]) fetch(query string) {
	var resp struct {
		Data struct {
			Project *T @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = r.service.Do(gql.GraphQLQuery{Query: query}, &resp)
	if resp.Data.Project == nil {
		r.fetch(getProject)
	}
}

func fetchAs[T any](service gql.Service, query string) {
	var resp struct {
		Data struct {
			Project *T @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
	if resp.Data.Project == nil {
		fetchAs[T](service, getProject)
	}
}
`

// pairFixture is a decoder typed by the second of two receiver type
// parameters, called on an instance whose first type argument cannot hold the
// object. Only the pairing the declaration spells binds the decoder to the
// node: paired the other way round, the object would be judged into bool. The
// type of the one field the document selects is written in place of STARS.
const pairFixture = `package pair

import "fixture/gql"

const getProject = @@
query { project(fullPath: "x") { stars } }
@@

type projectNode struct {
	Stars STARS @@json:"stars"@@
}

type client[K any, T any] struct {
	service gql.Service
}

func (c *client[K, T]) fetch(query string) {
	var resp struct {
		Data struct {
			Project *T @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = c.service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func get(service gql.Service) {
	(&client[bool, projectNode]{service: service}).fetch(getProject)
}
`

// receiverSource writes receiverFixture and pairFixture with the field type
// given, and the methods given appended to the first.
func receiverSource(stars, more string) map[string]string {
	return map[string]string{
		"receiver": strings.NewReplacer("STARS", stars, "MORE", more).Replace(receiverFixture),
		"pair":     strings.ReplaceAll(pairFixture, "STARS", stars),
	}
}

// TestRun_FixtureWhoseDecoderIsTypedByAGenericReceiver_JudgesTheTypeTheReceiverNames
// verifies that a wrapper that is a method of a generic type has its decoder
// judged as the type the receiver it is called on names.
//
// A method has no type parameters of its own and go/types records no instance
// for a method selector, so a binding read only from the call's instance left
// every such decoder typed by a parameter nothing binds: the run passed a
// string field for an Int, counting the position as a selection nothing reads.
// The binding is read off the receiver instead, both where the call is made on
// an instance and where a sibling method, whose receiver names the parameter
// U, hands the document on to be named by its own caller. A receiver with two
// parameters pairs them with its type arguments in the order the type
// declares them, which is what binds the decoder to the node rather than to
// the bool beside it. Once the field is an int every pairing agrees, and
// nothing is left for the summary to count as unread or unjudged.
func TestRun_FixtureWhoseDecoderIsTypedByAGenericReceiver_JudgesTheTypeTheReceiverNames(t *testing.T) {
	t.Run("a field that cannot hold what GitLab sends fails the run", func(t *testing.T) {
		status, out, errOut := runFixture(t, receiverSource("string", ""), true)

		if status != 1 {
			t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
		}
		for _, want := range []string{
			"fixture/receiver getProject (receiver/receiver.go:23, handed over at receiver/receiver.go:31)\n" +
				"    - data.project.stars: Int! is sent as a JSON integer and is decoded into string\n",
			"fixture/receiver getProject (receiver/receiver.go:23, handed over at receiver/receiver.go:32)\n" +
				"    - data.project.stars: Int! is sent as a JSON integer and is decoded into string\n",
			"fixture/pair getProject (pair/pair.go:23, handed over at pair/pair.go:27)\n" +
				"    - data.project.stars: Int! is sent as a JSON integer and is decoded into string\n",
			"\naudit_graphql_shapes: 3 disagreement(s) in 3 pairing(s), 0 unpaired or unreadable, 0 stale declaration(s) (",
		} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(errOut, want) {
					t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
				}
			})
		}
	})
	t.Run("a field that holds it passes with nothing counted as unread", func(t *testing.T) {
		status, out, errOut := runFixture(t, receiverSource("int", ""), true)

		if status != 0 {
			t.Fatalf("run() = %d, want 0; stdout:\n%s\nstderr:\n%s", status, out, errOut)
		}
		for _, want := range []string{
			"    ok  fixture/receiver getProject (receiver/receiver.go:23, handed over at receiver/receiver.go:31)\n",
			"    ok  fixture/receiver getProject (receiver/receiver.go:23, handed over at receiver/receiver.go:32)\n",
			"    ok  fixture/pair getProject (pair/pair.go:23, handed over at pair/pair.go:27)\n",
			"\naudit_graphql_shapes: 3 pairing(s) agree with their documents, 0 selection(s) nothing reads (",
		} {
			t.Run(want, func(t *testing.T) {
				if !strings.Contains(out, want) {
					t.Errorf("run() stdout lacks %q:\n%s", want, out)
				}
			})
		}
		if strings.Contains(out, "unjudged") {
			t.Errorf("run() reports a position left unjudged although the receiver binds it:\n%s", out)
		}
	})
}

// unjudgedNote is the line -v writes under a pairing for a position typed by
// a parameter no caller binds.
const unjudgedNote = "    ~ data.project: typed by a parameter no caller binds, so it is left unjudged\n"

// unboundPairings are the headings of the three pairings unboundParameterSources
// adds, each holding one position left unjudged.
var unboundPairings = []string{
	"fixture/receiver getProject (receiver/receiver.go:23, handed over at receiver/receiver.go:36)\n",
	"fixture/receiver getProject (receiver/receiver.go:49, handed over at receiver/receiver.go:51)\n",
	"fixture/receiver getProject (receiver/receiver.go:61, handed over at receiver/receiver.go:63)\n",
}

// unjudgedSummary is what both summaries say of those three.
const unjudgedSummary = ", 3 position(s) in 3 pairing(s) left unjudged, typed by a parameter no caller binds ("

// TestRun_FixtureWhoseTypeParameterNothingBinds_CountsItApartAndPasses
// verifies what becomes of a position typed by a parameter no caller binds:
// it is noted under -v, it does not fail the run, and the summary counts it on
// its own rather than among the selections nothing reads, and leaves the
// pairing holding it out of those that agree.
//
// Those are different statements. A selection nothing reads was judged and
// found unread; a position typed by an unbound parameter was never judged, and
// a summary that adds the two, or counts the pairing among those that agree,
// tells a reader the run looked at a decoder it did not. The retriers are the
// second reason the positions are held here: a method that retries on its own
// receiver, and a generic function that retries under its own type parameter,
// bind the parameter to itself, which a walk following bindings followed
// forever (the function's did before the method's was bound at all), so the
// run is also held to ending there with a note.
func TestRun_FixtureWhoseTypeParameterNothingBinds_CountsItApartAndPasses(t *testing.T) {
	status, out, errOut := runFixture(t, receiverSource("int", unboundParameterSources), true)

	if status != 0 {
		t.Fatalf("run() = %d, want 0; stdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
	wants := []string{
		"    ok  fixture/receiver getProject (receiver/receiver.go:23, handed over at receiver/receiver.go:31)\n",
		"\naudit_graphql_shapes: 3 pairing(s) agree with their documents, 0 selection(s) nothing reads" + unjudgedSummary,
	}
	for _, heading := range unboundPairings {
		wants = append(wants, heading+unjudgedNote)
	}
	for _, want := range wants {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(out, want) {
				t.Errorf("run() stdout lacks %q:\n%s", want, out)
			}
		})
	}
}

// TestRun_FailingFixtureWithATypeParameterNothingBinds_SaysSoOnTheFailingSummary
// verifies that a failing run counts the positions it left unjudged on the
// summary it ends with, as a passing run does, with -v and without it.
//
// A failing run is the one CI stops on, read without -v, and its summary is
// the last line it prints: a decoder it never judged must be named there too,
// or a reader fixing the disagreements it lists is told nothing about the
// pairings it could not look at. The count stays apart from the calls and
// documents that could not be paired or read, which fail the run, while these
// do not; -v adds the note under each pairing on stdout, and without it stdout
// carries nothing at all.
func TestRun_FailingFixtureWithATypeParameterNothingBinds_SaysSoOnTheFailingSummary(t *testing.T) {
	const summary = "\naudit_graphql_shapes: 3 disagreement(s) in 6 pairing(s), 0 unpaired or unreadable, 0 stale declaration(s)" + unjudgedSummary

	t.Run("without -v", func(t *testing.T) {
		status, out, errOut := runFixture(t, receiverSource("string", unboundParameterSources), false)

		if status != 1 {
			t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
		}
		if out != "" {
			t.Errorf("run() stdout = %q, want nothing without -v", out)
		}
		if !strings.Contains(errOut, summary) {
			t.Errorf("run() stderr lacks %q:\n%s", summary, errOut)
		}
		if strings.Contains(errOut, unjudgedNote) {
			t.Errorf("run() stderr names an unjudged position without -v:\n%s", errOut)
		}
	})
	t.Run("with -v", func(t *testing.T) {
		status, out, errOut := runFixture(t, receiverSource("string", unboundParameterSources), true)

		if status != 1 {
			t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
		}
		if !strings.Contains(errOut, summary) {
			t.Errorf("run() stderr lacks %q:\n%s", summary, errOut)
		}
		for _, heading := range unboundPairings {
			t.Run(heading, func(t *testing.T) {
				if !strings.Contains(out, heading+unjudgedNote) {
					t.Errorf("run() stdout lacks %q:\n%s", heading+unjudgedNote, out)
				}
			})
		}
	})
}

// numberFixture decodes every kind of scalar the judge distinguishes into
// encoding/json.Number, through a pointer and through an alias too, and one
// into a type defined from it. Among the string scalars it holds one of each
// reading: the built-in ID and a BigInt, whose text may be a number, and a
// global ID and a time, whose text never is, the last two under a ",string"
// option as well.
const numberFixture = `package number

import (
	"encoding/json"

	"fixture/gql"
)

const getProject = @@
query { project(fullPath: "x") { id gid createdAt stars score runtime size archived severity counted: stars aliased: score stamp: createdAt key: gid } }
@@

type count json.Number

type num = json.Number

type node struct {
	ID       json.Number  @@json:"id"@@
	Gid      json.Number  @@json:"gid"@@
	Created  json.Number  @@json:"createdAt"@@
	Stars    json.Number  @@json:"stars"@@
	Score    *json.Number @@json:"score"@@
	Runtime  json.Number  @@json:"runtime"@@
	Size     json.Number  @@json:"size"@@
	Archived json.Number  @@json:"archived"@@
	Severity json.Number  @@json:"severity"@@
	Counted  count        @@json:"counted"@@
	Aliased  num          @@json:"aliased"@@
	Stamp    int64        @@json:"stamp,string"@@
	Key      json.Number  @@json:"key,string"@@
}

func send(service gql.Service) {
	var resp struct {
		Data struct {
			Project *node @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: getProject}, &resp)
}
`

// TestRun_FixtureDecodingIntoJSONNumber_JudgesWhatEncodingJSONWouldDo verifies
// that json.Number is held to what encoding/json does with it rather than to
// its kind.
//
// It is a string kind, and a judge reading kinds alone refused it every
// number GitLab sends, which is what the type exists to decode: measured on Go
// 1.27.1, under both JSON engines, it takes a JSON integer and a JSON number
// with a fraction as the text they were written in, and it takes a JSON
// string only when the string's text is a number. So an Int, a Float and a
// Duration are held, through a pointer or an alias alike, and so is a BigInt,
// a number sent as a string, and the built-in ID, whose form GraphQL leaves
// to the server; an enum value is refused, being a name, and so is a boolean.
// So are a global ID and a time, whose text is a URI and an ISO 8601 stamp and
// never a number, which is also why a ",string" option refuses them: the
// option reads the same literal out of the string that json.Number does. A
// type defined from json.Number is no longer the type encoding/json
// recognizes, and refuses a number as any string does.
func TestRun_FixtureDecodingIntoJSONNumber_JudgesWhatEncodingJSONWouldDo(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"number": numberFixture}, true)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
	const text = ", which takes a JSON string only when its text is a number\n"
	const option = ` under a ",string" option, which reads only a number or a boolean written as a JSON string's text` + "\n"
	for _, want := range []string{
		"fixture/number getProject (number/number.go:39)\n",
		"    - data.project.gid: VulnerabilityID! is sent as a JSON string and is decoded into json.Number" + text,
		"    - data.project.createdAt: Time! is sent as a JSON string and is decoded into json.Number" + text,
		"    - data.project.archived: Boolean! is sent as a JSON boolean and is decoded into json.Number\n",
		"    - data.project.severity: Severity! is sent as a JSON string and is decoded into json.Number" + text,
		"    - data.project.counted: Int! is sent as a JSON integer and is decoded into number.count\n",
		"    - data.project.stamp: Time! is sent as a JSON string and is decoded into int64" + option,
		"    - data.project.key: VulnerabilityID! is sent as a JSON string and is decoded into json.Number" + option,
		"\naudit_graphql_shapes: 7 disagreement(s) in 1 pairing(s), 0 unpaired or unreadable, 0 stale declaration(s) (",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(errOut, want) {
				t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
			}
		})
	}
	for _, accepted := range []string{"data.project.id:", "data.project.stars:", "data.project.score:", "data.project.runtime:", "data.project.size:", "data.project.aliased:"} {
		t.Run(accepted, func(t *testing.T) {
			if strings.Contains(errOut+out, accepted) {
				t.Errorf("run() reports %q, which encoding/json decodes into json.Number:\nstdout:\n%s\nstderr:\n%s", accepted, out, errOut)
			}
		})
	}
}

// tracedFixture traces a document back to a local the function declares before
// assigning, and holds four calls the audit must not read as sends: one named
// Do with a single argument, one named Do whose first argument is some other
// type of its own, one of another name that takes a request and a decode
// target just as Do does, and a document reached through a selector on a
// selector.
const tracedFixture = `package traced

import "fixture/gql"

const sent = @@
query { project(fullPath: "x") { id } }
@@

const alsoSent = @@
query { project(fullPath: "x") { name } }
@@

type inner struct {
	Query string
}

type holder struct {
	Inner inner
}

type token struct{}

type fewArgs struct{}

func (fewArgs) Do(one int) {}

type otherQuery struct{}

func (otherQuery) Do(first token, second int) {}

type preparer struct{}

func (preparer) Prepare(query gql.GraphQLQuery, response any) {}

type response struct {
	Data struct {
		Project *struct {
			ID string @@json:"id"@@
		} @@json:"project"@@
	} @@json:"data"@@
}

func viaDeclaredLocal(service gql.Service) {
	sink := map[string]string{}
	sink["k"] = "v"
	var query string
	query = sent
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func viaSecondName(service gql.Service) {
	first, query := sent, alsoSent
	_ = first
	var resp struct {
		Data struct {
			Project *struct {
				Name string @@json:"name"@@
			} @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: query}, &resp)
}

func viaNestedSelector(service gql.Service, h holder) {
	var resp response
	_, _ = service.Do(gql.GraphQLQuery{Query: h.Inner.Query}, &resp)
}

func notSends() {
	fewArgs{}.Do(1)
	otherQuery{}.Do(token{}, 2)
	preparer{}.Prepare(gql.GraphQLQuery{Query: sent}, &response{})
}
`

// TestRun_FixtureWithCallsThatOnlyLookLikeSends_PairsTheOneThatIsOne verifies
// what the pairing walk takes a send to be, and what it takes a document to
// be, at the two places a wrong answer would be silent.
//
// A method named Do is not a send: the audit is looking for one that carries a
// request and a decode target, and reading either of the other two as a send
// would report a decoder that does not exist. Nor is a method that carries
// both under another name, since only Do sends. A local declared before it is
// assigned still yields the document it is given, so the declaration
// contributing nothing must not stand in for the assignment that follows it,
// and a local that is the second name of a multiple assignment takes the
// second value rather than the first. And a document reached through a
// selector on a selector is not a parameter hand-over, so it is reported as
// built at run time rather than traced to a caller that was never asked.
func TestRun_FixtureWithCallsThatOnlyLookLikeSends_PairsTheOneThatIsOne(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"traced": tracedFixture}, true)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
	for _, testCase := range []struct {
		name string
		want string
	}{
		{name: "the document a declared local is later given is the one judged", want: "    ok  fixture/traced sent (traced/traced.go:"},
		{name: "a local that is the second name takes the second value", want: "    ok  fixture/traced alsoSent (traced/traced.go:"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if !strings.Contains(out, testCase.want) {
				t.Errorf("run() stdout lacks %q:\n%s", testCase.want, out)
			}
		})
	}
	t.Run("a selector on a selector is reported rather than traced to a caller", func(t *testing.T) {
		want := "the document is built at run time, from h.Inner.Query, so nothing can be judged before a request is made"
		if !strings.Contains(errOut, want) {
			t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
		}
	})
	t.Run("nothing else in the package is read as a send", func(t *testing.T) {
		if got := strings.Count(out, "    ok  fixture/traced"); got != 2 {
			t.Errorf("run() paired %d call(s) in the package, want the two sends:\n%s", got, out)
		}
	})
}

// quietProblemFixture sends one document every decoder agrees with and
// declares a second that nothing sends, so the run has a problem and no
// disagreement.
const quietProblemFixture = `package quiet

import "fixture/gql"

const sent = @@
query { project(fullPath: "x") { id } }
@@

const nobody = @@
query { project(fullPath: "x") { name } }
@@

func send(service gql.Service) {
	var resp struct {
		Data struct {
			Project *struct {
				ID string @@json:"id"@@
			} @@json:"project"@@
		} @@json:"data"@@
	}
	_, _ = service.Do(gql.GraphQLQuery{Query: sent}, &resp)
}
`

// TestRun_AProblemWithNoDisagreement_StillFails verifies the second leg of the
// failing condition on its own. Every pairing agrees, so the disagreement
// count is zero and decides nothing: what fails the run is the document no
// send carries, and a run that reported it and exited 0 would leave a decoder
// judged by nobody in a green build.
func TestRun_AProblemWithNoDisagreement_StillFails(t *testing.T) {
	status, out, errOut := runFixture(t, map[string]string{"quiet": quietProblemFixture}, false)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out, errOut)
	}
	if want := "0 disagreement(s) in 1 pairing(s), 1 unpaired or unreadable, 0 stale declaration(s)"; !strings.Contains(errOut, want) {
		t.Errorf("run() stderr lacks %q:\n%s", want, errOut)
	}
}

// TestRun_WhenTheReportCannotBeWritten_SaysWhyAndFails verifies that a -report
// path the run cannot write to ends the run with the reason.
//
// The alternative is worse than a failure: the summary line names the file it
// wrote, so a swallowed write error hands a reader a path to a report that is
// not there, and the run that was asked for the sent list exits 0 having
// produced none.
func TestRun_WhenTheReportCannotBeWritten_SaysWhyAndFails(t *testing.T) {
	var out, errOut bytes.Buffer
	status := run(auditRun{
		dir:        fixtureModule(t, map[string]string{"pinned": pinnedFixture}),
		patterns:   []string{"./..."},
		schemaPath: schemaFile(t, testSchema),
		reportPath: filepath.Join(t.TempDir(), "no-such-directory", "sent.json"),
	}, &out, &errOut)

	if status != 1 {
		t.Fatalf("run() = %d, want 1; stdout:\n%s\nstderr:\n%s", status, out.String(), errOut.String())
	}
	if !strings.Contains(errOut.String(), "write the sent report") {
		t.Errorf("run() stderr = %q, want it to name the write it could not do", errOut.String())
	}
	if strings.Contains(out.String(), "sent.json") {
		t.Errorf("run() stdout names a report it did not write:\n%s", out.String())
	}
}

// TestRelative_APathThatCannotBeMadeRelative_IsLeftAsItIs verifies the other
// half of the trim. filepath.Rel refuses a relative path against an absolute
// root, and a position that cannot be trimmed is printed as it was recorded
// rather than dropped, since a finding without a file is unactionable.
func TestRelative_APathThatCannotBeMadeRelative_IsLeftAsItIs(t *testing.T) {
	position := token.Position{Filename: filepath.Join("relative", "file.go"), Line: 11}

	if got := relative(position, t.TempDir()); got != position.Filename+":11" {
		t.Errorf("relative(a relative path) = %q, want %q", got, position.Filename+":11")
	}
}

// underInternal moves fixture packages under internal/, which is the one tree
// the command's own patterns read.
func underInternal(sources map[string]string) map[string]string {
	moved := make(map[string]string, len(sources))
	for name, source := range sources {
		moved["internal/"+name] = source
	}
	return moved
}

// commandFixture is a module holding the receiver fixtures under internal/,
// where every pairing agrees, and one package beside internal/ that would fail
// the run if the command read it.
func commandFixture(t *testing.T) string {
	t.Helper()
	sources := underInternal(receiverSource("int", ""))
	sources["stray"] = strings.ReplaceAll(pairFixture, "STARS", "string")
	return fixtureModule(t, sources)
}

// TestRunMain_EveryFlagReachesTheRun verifies what main hands the run from
// the command line: -dir names the tree, -v lists what agreed, -schema names
// the file that judges, -report names where the sent list is written, the
// patterns are ./internal/... alone, and the declarations are the committed
// table.
//
// The last is why the run fails. A fixture module has none of the sends the
// committed declarations answer, so every one of them is stale there, which is
// exactly what a run handed the real table and not a fixture's must report;
// a command wired to no table would pass. The undecided packages are spent
// there for the same reason, and the fixture's own fields, which no table
// answers, fail beside them. The package beside internal/ is the
// patterns' witness: it disagrees with its document, so a run reading it
// would name it.
func TestRunMain_EveryFlagReachesTheRun(t *testing.T) {
	if len(declaredSent) == 0 {
		t.Fatal("declaredSent is empty, so a run handed it cannot be told from one handed nothing")
	}
	schema := schemaFile(t, testSchema)
	report := filepath.Join(t.TempDir(), "sent.json")
	var out, errOut bytes.Buffer

	status := runMain([]string{"-dir", commandFixture(t), "-v", "-schema", schema, "-report", report}, &out, &errOut)

	if status != 1 {
		t.Fatalf("runMain() = %d, want 1 for the stale declarations; stdout:\n%s\nstderr:\n%s", status, out.String(), errOut.String())
	}
	for _, testCase := range []struct{ name, stream, want string }{
		{
			name: "-dir and -v", stream: out.String(),
			want: "    ok  fixture/internal/pair getProject (internal/pair/pair.go:23, handed over at internal/pair/pair.go:27)\n",
		},
		{name: "-report", stream: out.String(), want: " -> " + report + "\n"},
		{name: "-schema", stream: errOut.String(), want: " types from " + schema + ", not the pinned schema)\n"},
		{
			name: "the committed declarations", stream: errOut.String(),
			want: fmt.Sprintf("0 disagreement(s) in 3 pairing(s), 0 unpaired or unreadable, %d stale declaration(s), 28 field(s) neither read nor declared (", len(declaredSent)+len(undecidedSent)+len(declaredArguments())),
		},
		{
			name: "a stale argument declaration by its key", stream: errOut.String(),
			want: "\nargument_declarations.go: " + declaredArguments()[0].key() + " is declared",
		},
		{name: "the committed undecided packages", stream: errOut.String(), want: "sent_declarations.go: " + undecidedSent[0] + " is listed as holding fields nobody has decided about"},
		{name: "a stale declaration by its key", stream: errOut.String(), want: "sent_declarations.go: " + declaredSent[0].key() + " is declared"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if !strings.Contains(testCase.stream, testCase.want) {
				t.Errorf("the stream lacks %q:\n%s", testCase.want, testCase.stream)
			}
		})
	}
	if strings.Contains(out.String()+errOut.String(), "stray") {
		t.Errorf("runMain() read a package outside ./internal/...:\nstdout:\n%s\nstderr:\n%s", out.String(), errOut.String())
	}
	if _, err := os.Stat(report); err != nil {
		t.Errorf("runMain() did not write the report -report names: %v", err)
	}
}

// TestRunMain_ACommandLineItCannotRead_EndsAsTheFlagPackageWould verifies the
// two statuses a command line decides before anything runs: -h asks for the
// usage and is answered with it and 0, and a flag nobody defined is refused
// with 2, both on stderr and neither with a run.
func TestRunMain_ACommandLineItCannotRead_EndsAsTheFlagPackageWould(t *testing.T) {
	for _, testCase := range []struct {
		name       string
		args       []string
		wantStatus int
		wantErr    string
	}{
		{name: "-h", args: []string{"-h"}, wantStatus: 0, wantErr: "  -schema string\n"},
		{name: "an unknown flag", args: []string{"-nope"}, wantStatus: 2, wantErr: "flag provided but not defined: -nope\n"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var out, errOut bytes.Buffer

			status := runMain(testCase.args, &out, &errOut)

			if status != testCase.wantStatus {
				t.Errorf("runMain(%q) = %d, want %d", testCase.args, status, testCase.wantStatus)
			}
			if !strings.Contains(errOut.String(), testCase.wantErr) {
				t.Errorf("runMain(%q) stderr lacks %q:\n%s", testCase.args, testCase.wantErr, errOut.String())
			}
			if out.Len() != 0 {
				t.Errorf("runMain(%q) wrote to stdout:\n%s", testCase.args, out.String())
			}
		})
	}
}

// TestMain_HandsRunMainTheProcessAndExitsWithItsStatus verifies the one thing
// main does: it hands runMain the process's arguments after the program name,
// its standard output and its standard error in that order, and exits with
// what runMain returns. Each case is held on both streams, since handed over
// the other way round the text is not lost, only moved, and the streams are
// read when main runs, so replacing them here is what main sees.
func TestMain_HandsRunMainTheProcessAndExitsWithItsStatus(t *testing.T) {
	previousExit, previousArgs := exitProcess, os.Args
	previousStdout, previousStderr := os.Stdout, os.Stderr
	t.Cleanup(func() {
		exitProcess, os.Args = previousExit, previousArgs
		os.Stdout, os.Stderr = previousStdout, previousStderr
	})
	root := commandFixture(t)
	for _, testCase := range []struct {
		name       string
		args       []string
		wantStatus int
		wantOut    string
		wantErr    string
	}{
		{
			name: "a run", args: []string{"-dir", root, "-v", "-schema", schemaFile(t, testSchema)}, wantStatus: 1,
			wantOut: "    ok  fixture/internal/pair getProject (", wantErr: " stale declaration(s), ",
		},
		{name: "an unknown flag", args: []string{"-nope"}, wantStatus: 2, wantErr: "flag provided but not defined: -nope\n"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var statuses []int
			exitProcess = func(status int) { statuses = append(statuses, status) }
			dir := t.TempDir()
			stdout, stderr := createStream(t, filepath.Join(dir, "stdout")), createStream(t, filepath.Join(dir, "stderr"))
			os.Args = append([]string{"audit_graphql_shapes"}, testCase.args...)
			os.Stdout, os.Stderr = stdout, stderr

			main()

			os.Stdout, os.Stderr = previousStdout, previousStderr
			if len(statuses) != 1 || statuses[0] != testCase.wantStatus {
				t.Errorf("main() exited with %v, want [%d]", statuses, testCase.wantStatus)
			}
			out, errOut := readStream(t, stdout), readStream(t, stderr)
			if (testCase.wantOut == "" && out != "") || !strings.Contains(out, testCase.wantOut) {
				t.Errorf("main() stdout = %q, want it to hold %q and nothing if that is empty", out, testCase.wantOut)
			}
			if !strings.Contains(errOut, testCase.wantErr) {
				t.Errorf("main() stderr lacks %q:\n%s", testCase.wantErr, errOut)
			}
		})
	}
}

// createStream creates an empty file to stand in for one of the process's
// streams.
func createStream(t *testing.T, name string) *os.File {
	t.Helper()
	file, err := os.Create(name) //#nosec G304 -- a file under the test's own temporary directory
	if err != nil {
		t.Fatalf("prepare %s: %v", name, err)
	}
	return file
}

// readStream closes a stand-in stream and returns what was written to it.
func readStream(t *testing.T, file *os.File) string {
	t.Helper()
	if err := file.Close(); err != nil {
		t.Fatalf("close %s: %v", file.Name(), err)
	}
	written, err := os.ReadFile(file.Name())
	if err != nil {
		t.Fatalf("read %s: %v", file.Name(), err)
	}
	return string(written)
}
