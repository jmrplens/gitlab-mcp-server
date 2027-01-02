// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"errors"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/graphqldocs"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/graphqlschema"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/orbit"
)

// narrowRelease is a release schema small enough to read: the gitlab.com pin
// has fields it does not, which is the whole situation the pass is for.
const narrowRelease = "type Query {\n  ok: Boolean\n}\n"

// fixtureReleaseSource is the record the release pass reports a narrow schema
// under.
var fixtureReleaseSource = graphqlschema.ReleaseSource{
	GitLabVersion: "19.5.0-ee", GitLabRevision: "883b289c40e", Origin: "the fixture", SHA256: "x",
	RetrievedAt: "2026-10-30", Types: 1,
}

// document builds one document a pass is handed.
func document(pkg, name, text string) graphqldocs.Document {
	return graphqldocs.Document{Package: pkg, Name: name, Position: token.Position{Filename: "/repo/" + name + ".go", Line: 3}, Text: text}
}

// TestJudgeRelease_SortsEveryRefusalByTheDeclarations verifies the pass over
// both sets of documents at once: a document the release accepts passes, one
// it refuses with no declaration fails the run, one a declaration answers is
// counted and passes, a declaration answering nothing fails the run, a
// client-go shell nobody can render is named rather than judged while one the
// walk rendered is judged like a constant, and the two sides are counted apart.
func TestJudgeRelease_SortsEveryRefusalByTheDeclarations(t *testing.T) {
	schema := cmdutil.Must(graphqlschema.Load([]byte(narrowRelease)))
	own := []graphqldocs.Document{
		document("fixture/ok", "accepted", "query { ok }"),
		document("fixture/new", "selectsANewField", "query { crashState }"),
		document("fixture/saas", "gitLabDotComOnly", "query { orbit }"),
	}
	sdk := sdkRead{documents: []graphqldocs.Document{
		document(graphqldocs.SDKImportPath, "sdkAccepted", "query { ok }"),
		document(graphqldocs.SDKImportPath, "sdkSelectsANewField", "query { closedBy }"),
		{
			Package: graphqldocs.SDKImportPath, Name: "assembled", Position: token.Position{Filename: "/mod/workitems.go", Line: 5},
			Text: "query { ok }", Assembly: &graphqldocs.Assembly{},
		},
		{
			Package: graphqldocs.SDKImportPath, Name: "shell", Position: token.Position{Filename: "/mod/workitems.go", Line: 9},
			Text: "query { {{ .Fields }} }", Assembly: &graphqldocs.Assembly{Unrendered: "the fields are the caller's"},
		},
	}}
	declarations := []releaseDeclaration{
		{Package: "fixture/saas", Document: "gitLabDotComOnly", Reason: "served by GitLab.com alone"},
		{Package: "fixture/gone", Document: "renamed", Reason: "a document that is not there any more"},
	}

	verdict := judgeRelease(schema, own, sdk, declarations)

	if !verdict.failed() {
		t.Error("the pass does not fail a run with an undeclared refusal and a stale declaration")
	}
	if got := labels(verdict.refused); !equal(got, []string{"selectsANewField", "sdkSelectsANewField"}) {
		t.Errorf("refused = %v, want the two undeclared refusals, this repository's first", got)
	}
	if got := labels(verdict.declared); !equal(got, []string{"gitLabDotComOnly"}) {
		t.Errorf("declared = %v, want the one a declaration answers", got)
	}
	if len(verdict.stale) != 1 || verdict.stale[0].Document != "renamed" {
		t.Errorf("stale = %+v, want the declaration naming a document that is not there", verdict.stale)
	}
	if len(verdict.unjudged) != 1 || !strings.Contains(verdict.unjudged[0], "shell (workitems.go:9), assembled at run time: the fields are the caller's") {
		t.Errorf("unjudged = %v, want the shell named with where it is and why", verdict.unjudged)
	}
	counts := [4]int{verdict.judged, verdict.ownRefusals, verdict.sdkJudged, verdict.sdkRefusals}
	if counts != [4]int{3, 2, 3, 1} {
		t.Errorf("judged, refused, client-go judged, client-go refused = %v, want [3 2 3 1]", counts)
	}
}

// TestJudgeRelease_ADeclarationOfAnotherDocument_AnswersNothing verifies that a
// declaration answers the document it names and no other of the same package,
// and that the declaration left over fails the run on its own.
func TestJudgeRelease_ADeclarationOfAnotherDocument_AnswersNothing(t *testing.T) {
	schema := cmdutil.Must(graphqlschema.Load([]byte(narrowRelease)))
	documents := []graphqldocs.Document{document("fixture/saas", "declared", "query { orbit }")}
	declarations := []releaseDeclaration{
		{Package: "fixture/saas", Document: "another", Reason: "a document of the same package that is accepted"},
		{Package: "fixture/saas", Document: "declared", Reason: "served by GitLab.com alone"},
	}

	verdict := judgeRelease(schema, documents, sdkRead{}, declarations)

	if len(verdict.refused) != 0 || len(verdict.declared) != 1 {
		t.Errorf("refused = %v, declared = %v; want the one refusal answered", labels(verdict.refused), labels(verdict.declared))
	}
	if len(verdict.stale) != 1 || verdict.stale[0].Document != "another" {
		t.Errorf("stale = %+v, want the declaration of the other document", verdict.stale)
	}
	if !verdict.failed() {
		t.Error("the pass does not fail a run whose only finding is a stale declaration")
	}
}

// TestJudgeRelease_AnInlineDocument_IsAnsweredByItsOperationOnly verifies a
// declaration of a document written inline answers the one whose operation
// it names, leaves another inline document of the same package refused, and
// is stale when no refused document holds that operation.
func TestJudgeRelease_AnInlineDocument_IsAnsweredByItsOperationOnly(t *testing.T) {
	schema := cmdutil.Must(graphqlschema.Load([]byte(narrowRelease)))
	sdk := sdkRead{documents: []graphqldocs.Document{
		document(graphqldocs.SDKImportPath, "", "query GetLater { later }"),
		document(graphqldocs.SDKImportPath, "", "query GetOther { other }"),
	}}
	declarations := []releaseDeclaration{
		{Package: graphqldocs.SDKImportPath, Document: "an inline document", Operation: "GetLater", Reason: "no action sends it"},
		{Package: graphqldocs.SDKImportPath, Document: "an inline document", Operation: "GetGone", Reason: "an operation that is not there"},
	}

	verdict := judgeRelease(schema, nil, sdk, declarations)

	if len(verdict.declared) != 1 || operationName(verdict.declared[0].Document.Text) != "GetLater" {
		t.Errorf("declared = %+v, want the GetLater document alone", verdict.declared)
	}
	if len(verdict.refused) != 1 || operationName(verdict.refused[0].Document.Text) != "GetOther" {
		t.Errorf("refused = %+v, want the GetOther document, which no declaration names", verdict.refused)
	}
	if len(verdict.stale) != 1 || verdict.stale[0].Operation != "GetGone" {
		t.Errorf("stale = %+v, want the declaration of an operation no document holds", verdict.stale)
	}
}

// TestReleaseDeclarations_Entries_NameTheirDocumentAndSayWhy verifies every
// declaration of the committed table carries a reason, and that one of a
// document written inline names its operation, without which it would answer
// every inline document of its package.
func TestReleaseDeclarations_Entries_NameTheirDocumentAndSayWhy(t *testing.T) {
	for _, declared := range releaseDeclarations() {
		t.Run(declared.Package+" "+declared.Document+" "+declared.Operation, func(t *testing.T) {
			if strings.TrimSpace(declared.Reason) == "" {
				t.Error("the declaration gives no reason")
			}
			if declared.Document == "an inline document" && declared.Operation == "" {
				t.Error("the declaration of an inline document names no operation")
			}
		})
	}
}

// TestDocumentLabel_Shapes_NameTheOperationOfAnInlineDocument verifies the
// report names a declared document by its label, adds the operation of one
// written inline, and falls back to the label when the text names none.
func TestDocumentLabel_Shapes_NameTheOperationOfAnInlineDocument(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		document graphqldocs.Document
		want     string
	}{
		{name: "a named document", document: document("fixture/ok", "accepted", "query Accepted { ok }"), want: "accepted"},
		{name: "an inline operation", document: document("fixture/ok", "", "query GetLater { later }"), want: "an inline document (GetLater)"},
		{name: "an anonymous inline query", document: document("fixture/ok", "", "query { ok }"), want: "an inline document"},
		{name: "an inline fragment definition", document: document("fixture/ok", "", "fragment Fields on Query { ok }"), want: "an inline document"},
		{name: "text that does not parse", document: document("fixture/ok", "", "query {"), want: "an inline document"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if got := documentLabel(testCase.document); got != testCase.want {
				t.Errorf("documentLabel() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestReportRelease_AStaleInlineDeclaration_NamesItsOperation verifies the
// stale line of a declaration of an inline document says which operation it
// waited for.
func TestReportRelease_AStaleInlineDeclaration_NamesItsOperation(t *testing.T) {
	verdict := releaseVerdict{stale: []releaseDeclaration{{Package: "fixture/sdk", Document: "an inline document", Operation: "GetGone"}}}
	var out, errOut bytes.Buffer

	reportRelease(verdict, fixtureReleaseSource, []string{"/repo"}, &out, &errOut)

	if want := "the release declaration for fixture/sdk an inline document (GetGone) answers nothing"; !strings.Contains(errOut.String(), want) {
		t.Errorf("the report does not contain %q:\n%s", want, errOut.String())
	}
}

// TestJudgeRelease_EverythingAccepted_Passes verifies the clean pass, and that
// a client-go module with no document to send refuses nothing rather than
// reporting an audit of nothing.
func TestJudgeRelease_EverythingAccepted_Passes(t *testing.T) {
	schema := cmdutil.Must(graphqlschema.Load([]byte(narrowRelease)))

	verdict := judgeRelease(schema, []graphqldocs.Document{document("fixture/ok", "accepted", "query { ok }")}, sdkRead{}, nil)

	if verdict.failed() || len(verdict.refused)+len(verdict.declared)+len(verdict.stale) != 0 || verdict.sdkJudged != 0 {
		t.Errorf("verdict = %+v, want a clean pass over one document and no client-go one", verdict)
	}
}

// TestJudgeRelease_ClientGoNotRead_FailsTheRun verifies that a pass which could
// not read client-go's documents fails: half of what this server sends left
// unjudged is not a pass.
func TestJudgeRelease_ClientGoNotRead_FailsTheRun(t *testing.T) {
	schema := cmdutil.Must(graphqlschema.Load([]byte(narrowRelease)))

	verdict := judgeRelease(schema, []graphqldocs.Document{document("fixture/ok", "accepted", "query { ok }")},
		sdkRead{err: errors.New("no client-go here")}, nil)

	if !verdict.failed() {
		t.Error("the pass does not fail a run that read no client-go document")
	}
}

// TestReportRelease_SaysWhatFailedAndWhatPassed verifies the report: each
// undeclared refusal under the sentence that says what it costs and where to
// declare one, each stale declaration with the file to remove it from, the
// unread client-go module, the unjudged shells, and the one summary line with
// both counts and the release that judged them.
func TestReportRelease_SaysWhatFailedAndWhatPassed(t *testing.T) {
	refusal := graphqldocs.Refusal{
		Document: document("fixture/new", "selectsANewField", "query { crashState }"),
		Reasons:  []string{`Cannot query field "crashState" on type "Query".`},
	}
	verdict := releaseVerdict{
		judged: 3, ownRefusals: 2, sdkJudged: 2, sdkRefusals: 0,
		refused:  []graphqldocs.Refusal{refusal},
		declared: []graphqldocs.Refusal{{Document: document("fixture/saas", "gitLabDotComOnly", "query { orbit }")}},
		stale:    []releaseDeclaration{{Package: "fixture/gone", Document: "renamed"}},
		unjudged: []string{"shell (workitems.go:9), assembled at run time: the fields are the caller's"},
		sdkErr:   errors.New("no client-go here"),
	}
	var out, errOut bytes.Buffer

	reportRelease(verdict, fixtureReleaseSource, []string{"/repo"}, &out, &errOut)

	for _, testCase := range []struct{ name, stream, want string }{
		{name: "the unread module", stream: errOut.String(), want: "client-go's documents were not read, so the release cannot judge them: no client-go here"},
		{name: "the refusal's heading", stream: errOut.String(), want: "GitLab 19.5.0-ee, the release this server is pinned to, refuses 1 document(s) it sends"},
		{name: "where to declare one", stream: errOut.String(), want: "cmd/audit_graphql_documents/release.go"},
		{name: "the refusal", stream: errOut.String(), want: "fixture/new selectsANewField (selectsANewField.go:3)\n    - Cannot query field \"crashState\" on type \"Query\".\n"},
		{name: "the stale declaration", stream: errOut.String(), want: "the release declaration for fixture/gone renamed answers nothing"},
		{name: "the unjudged shell", stream: out.String(), want: "    not judged by the release: shell (workitems.go:9)"},
		{
			name: "the summary", stream: out.String(),
			want: "GitLab 19.5.0-ee accepts 1 of 3 document(s) of this repository and 2 of 2 of client-go's, and refuses 1 " +
				"declared in cmd/audit_graphql_documents/release.go (gitLabDotComOnly); 1 types of GitLab 19.5.0-ee (883b289c40e), from the fixture",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if !strings.Contains(testCase.stream, testCase.want) {
				t.Errorf("the stream does not contain %q:\n%s", testCase.want, testCase.stream)
			}
		})
	}
}

// TestRun_TheReleasePass_FailsADocumentOnlyThePinAccepts verifies the pass in
// the run make check-graphql-documents makes: a document the gitlab.com pin
// accepts and the release refuses fails the run, and with it accepted the run
// passes with the release's summary.
func TestRun_TheReleasePass_FailsADocumentOnlyThePinAccepts(t *testing.T) {
	stubRelease(t, "type Query {\n  vulnerability(id: VulnerabilityID!): Vulnerability\n}\n\n"+
		"scalar VulnerabilityID\n\ntype Vulnerability {\n  id: ID!\n  title: String\n}\n")
	stubSDK(t, func(string) ([]graphqldocs.Document, error) { return nil, nil })
	stubReleaseTable(t, nil)

	t.Run("a field only the pin has", func(t *testing.T) {
		var out, errOut bytes.Buffer
		status := run(auditRun{dir: fixtureModule(t, map[string]string{"sound": soundFixture}), patterns: []string{"./..."}, release: true}, &out, &errOut)
		if status != 1 {
			t.Fatalf("exit status %d, want 1: the release has no severity.\nstdout:\n%s\nstderr:\n%s", status, out.String(), errOut.String())
		}
		if !strings.Contains(errOut.String(), "fixture/sound getVulnerability") || !strings.Contains(errOut.String(), "severity") {
			t.Errorf("stderr does not name the document and the field:\n%s", errOut.String())
		}
		if !strings.Contains(out.String(), "1 document(s) accepted (") {
			t.Errorf("the pin's verdict is not reported beside the release's:\n%s", out.String())
		}
	})
	t.Run("a document both accept", func(t *testing.T) {
		accepted := strings.Replace(soundFixture, "      severity\n", "", 1)
		var out, errOut bytes.Buffer
		status := run(auditRun{dir: fixtureModule(t, map[string]string{"sound": accepted}), patterns: []string{"./..."}, release: true}, &out, &errOut)
		if strings.Contains(errOut.String(), "refuses") {
			t.Errorf("the release refused a document it has every field of:\n%s", errOut.String())
		}
		// The table is stubbed empty with the client-go documents, so nothing
		// in it can be stale against a fixture, and the run passes on the
		// document.
		if status != 0 {
			t.Errorf("exit status %d, want 0: the release accepts the document and no declaration is stale.\nstderr:\n%s", status, errOut.String())
		}
		if !strings.Contains(out.String(), "GitLab 19.5.0-ee accepts 1 of 1 document(s) of this repository and 0 of 0 of client-go's") {
			t.Errorf("stdout does not carry the release's summary:\n%s", out.String())
		}
	})
}

// TestRun_ASchemaOfItsOwn_AsksNoRelease verifies that a run judging by a
// schema it was handed does not also ask the release: it is already the
// comparison the release pass makes, against another schema.
func TestRun_ASchemaOfItsOwn_AsksNoRelease(t *testing.T) {
	stubSDK(t, func(string) ([]graphqldocs.Document, error) { return nil, nil })
	stubRelease(t, narrowRelease)
	narrow := filepath.Join(t.TempDir(), "narrow.graphql")
	if err := os.WriteFile(narrow, []byte(narrowRelease), 0o600); err != nil {
		t.Fatalf("prepare the fixture: %v", err)
	}
	var out, errOut bytes.Buffer

	run(auditRun{dir: fixtureModule(t, map[string]string{"ok": okFixture}), patterns: []string{"./..."}, schemaPath: narrow, release: true}, &out, &errOut)

	if strings.Contains(out.String()+errOut.String(), "19.5.0-ee") {
		t.Errorf("a run handed a schema asked the release too:\n%s\n%s", out.String(), errOut.String())
	}
}

// orbitSelfManagedMutations are the root fields of the three Orbit writes a
// self-managed instance is served (issue 2083), by the action that sends each.
var orbitSelfManagedMutations = map[string]string{
	"instance_start_trial": "orbitInstanceStartTrial",
	"exclude_group":        "orbitExcludedGroupCreate",
	"unexclude_group":      "orbitExcludedGroupDestroy",
}

// TestReleaseDeclarations_TheOrbitDocumentsTheReleaseAccepts_FollowTheInstanceClass
// holds what the table, which declares no document of this repository, says
// to the catalog: the 19.6 release schema accepts the Orbit documents, which
// no longer need a declaration. Every
// Orbit action but the three administrator writes is still declared
// GitLabDotComOnly, because a schema carrying the fields is not an instance
// serving the Knowledge Graph. The three are SelfManagedOnly, the instance
// class GitLab serves them on, and the release a self-managed instance runs
// carries each one's mutation, so the pass that accepts their documents is
// the one that judges what such an instance is sent.
func TestReleaseDeclarations_TheOrbitDocumentsTheReleaseAccepts_FollowTheInstanceClass(t *testing.T) {
	for _, declared := range releaseDeclarations() {
		if declared.Package != graphqldocs.SDKImportPath {
			t.Errorf("releaseDeclarations() declares %s %s, want no document of this repository: the release pin accepts every one", declared.Package, declared.Document)
		}
	}
	specs := orbit.ActionSpecs(nil)
	if len(specs) == 0 {
		t.Fatal("orbit.ActionSpecs() returned nothing to hold to an instance class")
	}
	release := cmdutil.Must(graphqlschema.ReleaseSchema())
	selfManaged := 0
	for _, spec := range specs {
		field, wantSelfManaged := orbitSelfManagedMutations[spec.Name]
		if spec.GitLabDotComOnly == spec.SelfManagedOnly {
			t.Errorf("orbit.%s: GitLabDotComOnly = %t and SelfManagedOnly = %t, want exactly one", spec.Name, spec.GitLabDotComOnly, spec.SelfManagedOnly)
		}
		if spec.SelfManagedOnly != wantSelfManaged {
			t.Errorf("orbit.%s: SelfManagedOnly = %t, want %t", spec.Name, spec.SelfManagedOnly, wantSelfManaged)
		}
		if !wantSelfManaged {
			continue
		}
		selfManaged++
		if release.Mutation == nil || release.Mutation.Fields.ForName(field) == nil {
			t.Errorf("orbit.%s sends Mutation.%s, which the release schema does not carry", spec.Name, field)
		}
	}
	if selfManaged != len(orbitSelfManagedMutations) {
		t.Errorf("orbit.ActionSpecs() holds %d of the %d self-managed writes", selfManaged, len(orbitSelfManagedMutations))
	}
}

// TestReleasePin_Default_IsTheEmbeddedReleasePin verifies what the release
// pass reads when no test hands it a schema: the release pin
// internal/graphqlschema embeds, with that pin's own record, so the gate
// judges by the file make check-graphql-schema holds to the REST record and
// not by a schema of its own.
func TestReleasePin_Default_IsTheEmbeddedReleasePin(t *testing.T) {
	embedded, err := graphqlschema.ReleaseSchema()
	if err != nil {
		t.Fatalf("graphqlschema.ReleaseSchema() error: %v", err)
	}
	record, err := graphqlschema.ReleaseSourceInfo()
	if err != nil {
		t.Fatalf("graphqlschema.ReleaseSourceInfo() error: %v", err)
	}

	schema, source := releasePin()

	if schema != embedded {
		t.Error("releasePin() returned a schema other than graphqlschema.ReleaseSchema()")
	}
	if source != record {
		t.Errorf("releasePin() reports %+v, want the embedded record %+v", source, record)
	}
}

// stubRelease hands the release pass a schema of its own for one test.
func stubRelease(t *testing.T, sdl string) {
	t.Helper()
	schema := cmdutil.Must(graphqlschema.Load([]byte(sdl)))
	original := releasePin
	releasePin = func() (*ast.Schema, graphqlschema.ReleaseSource) { return schema, fixtureReleaseSource }
	t.Cleanup(func() { releasePin = original })
}

// stubSDK hands the run client-go documents of its own for one test.
func stubSDK(t *testing.T, read func(string) ([]graphqldocs.Document, error)) {
	t.Helper()
	original := readSDKDocuments
	readSDKDocuments = read
	t.Cleanup(func() { readSDKDocuments = original })
}

// stubReleaseTable hands the release pass declarations of its own for one
// test.
func stubReleaseTable(t *testing.T, declarations []releaseDeclaration) {
	t.Helper()
	original := releaseTable
	releaseTable = func() []releaseDeclaration { return declarations }
	t.Cleanup(func() { releaseTable = original })
}

// labels names a list of refusals by their documents.
func labels(refusals []graphqldocs.Refusal) []string {
	names := make([]string, 0, len(refusals))
	for _, refusal := range refusals {
		names = append(names, refusal.Document.Label())
	}
	return names
}

// equal compares two lists of names in order.
func equal(got, want []string) bool {
	return strings.Join(got, "\n") == strings.Join(want, "\n")
}
