// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// graphql_test.go contains unit tests for GraphQL shared utilities:
// FormatGID and ParseGID round-tripping, the two pagination inputs
// (EffectiveFirst, Resolve, Variables and the declaration scan that keeps a
// document and the variables sent to it in step), PageInfoToOutput conversion,
// and FormatGraphQLPagination Markdown rendering.
package toolutil

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestGraphQLDocumentScanners_EveryScanAdvances verifies that the
// hand-written scans over a document always move forward, by driving all of
// them from one document under a deadline and failing on the stall instead of
// waiting for it.
//
// Every other test here asks what a scan returns, and none of them can ask
// this: a scan that stops advancing never returns, so the assertion under it
// is never reached. Each of these loops carries an index it moves itself —
// past a name, past an escaped quote inside a string, past a reference it has
// already matched — and a step in the wrong direction is a server that stops
// answering rather than one that answers wrongly.
//
// It is deliberately the first test in the package to parse a document. A
// scan that does not advance hangs every later test that parses one too, so
// the binary still ends at its own timeout; what this buys is that the first
// thing a reader sees names the cause, instead of a stack dump under
// whichever test the runner happened to be in.
//
// The document reaches each scan on purpose: a fragment with an escaped quote
// ahead of the operation (the keyword scan), a default value carrying one
// (the definition scan and the signature scan), a comment (the comment
// strip), and four variables declared and passed on (the declaration scan and
// the reference scan).
func TestGraphQLDocumentScanners_EveryScanAdvances(t *testing.T) {
	document := `# page (forward or backward)
fragment Names on Group { name(format: "a\")b") }
query Page($first: Int, $after: String = "a\")b", $last: Int, $before: String) {
  group(fullPath: "a\"b") {
    projects(first: $first, after: $after, last: $last, before: $before) { nodes { ...Names } }
  }
}`

	done := make(chan error, 1)
	go func() { done <- requireGraphQLVariables(document, graphQLCursorVariables) }()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("requireGraphQLVariables() = %v, want the document accepted", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a scan over the document did not finish in 10s: one of them is not advancing")
	}
}

// TestFormatGID verifies that FormatGID produces correctly formatted
// GitLab Global IDs for a variety of type names and numeric IDs.
// The test uses table-driven subtests covering simple types, nested
// type paths (e.g. "WorkItems::Type"), and zero IDs, and asserts that
// the returned string matches the expected "gid://gitlab/{type}/{id}" format.
func TestFormatGID(t *testing.T) {
	tests := []struct {
		name     string
		typeName string
		id       int64
		want     string
	}{
		{"vulnerability", "Vulnerability", 42, "gid://gitlab/Vulnerability/42"},
		{"project", "Project", 1, "gid://gitlab/Project/1"},
		{"work item", "WorkItem", 999, "gid://gitlab/WorkItem/999"},
		{"nested type", "WorkItems::Type", 5, "gid://gitlab/WorkItems::Type/5"},
		{"zero id", "Issue", 0, "gid://gitlab/Issue/0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatGID(tt.typeName, tt.id)
			if got != tt.want {
				t.Errorf("FormatGID(%q, %d) = %q, want %q", tt.typeName, tt.id, got, tt.want)
			}
		})
	}
}

// TestParseGID_Valid verifies that ParseGID correctly extracts the type name
// and numeric ID from well-formed GitLab GID strings. Table-driven subtests
// cover simple types, large IDs, and nested type paths such as
// "WorkItems::Type". Each subtest asserts that the returned type name and ID
// match the expected values and that no error is returned.
func TestParseGID_Valid(t *testing.T) {
	tests := []struct {
		name     string
		gid      string
		wantType string
		wantID   int64
	}{
		{"simple", "gid://gitlab/Vulnerability/42", "Vulnerability", 42},
		{"large id", "gid://gitlab/Project/123456", "Project", 123456},
		{"nested type", "gid://gitlab/WorkItems::Type/5", "WorkItems::Type", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typeName, id, err := ParseGID(tt.gid)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if typeName != tt.wantType {
				t.Errorf("typeName = %q, want %q", typeName, tt.wantType)
			}
			if id != tt.wantID {
				t.Errorf("id = %d, want %d", id, tt.wantID)
			}
		})
	}
}

// TestParseGID_Invalid verifies that ParseGID returns a non-nil error for
// every malformed GID variant. Table-driven subtests cover: empty string,
// missing "gid://gitlab/" prefix, wrong namespace, missing ID segment,
// missing type segment, missing slash separator, and non-numeric ID.
//
// Each subtest asserts which refusal it got, not merely that it got one. The
// three shapes are told apart by the message a model reads: a GID that is not
// one at all, a GID whose two halves are not both there, and a GID whose id is
// not a number — and the last one quotes the id, so the quoted span has to be
// the id itself rather than whatever sits a byte to either side of it.
func TestParseGID_Invalid(t *testing.T) {
	tests := []struct {
		name string
		gid  string
		want string
	}{
		{"empty", "", `must start with "gid://gitlab/"`},
		{"no prefix", "Vulnerability/42", `must start with "gid://gitlab/"`},
		{"wrong prefix", "gid://github/Issue/1", `must start with "gid://gitlab/"`},
		{"missing id", "gid://gitlab/Vulnerability/", "expected gid://gitlab/Type/ID"},
		{"missing type", "gid://gitlab//42", "expected gid://gitlab/Type/ID"},
		{"no slash separator", "gid://gitlab/Vulnerability", "expected gid://gitlab/Type/ID"},
		{"non-numeric id", "gid://gitlab/Vulnerability/abc", `ID "abc" is not a valid integer`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := ParseGID(tt.gid)
			if err == nil {
				t.Fatalf("expected error for GID %q, got nil", tt.gid)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ParseGID(%q) error = %v, want it to say %q", tt.gid, err, tt.want)
			}
		})
	}
}

// TestParseGID_Roundtrip verifies that FormatGID followed by ParseGID
// preserves both the type name and the numeric ID without loss. It asserts
// that no error is returned and that the recovered type name and ID are
// identical to the original inputs.
func TestParseGID_Roundtrip(t *testing.T) {
	typeName := "Vulnerability"
	id := int64(42)
	gid := FormatGID(typeName, id)
	gotType, gotID, err := ParseGID(gid)
	if err != nil {
		t.Fatalf("roundtrip error: %v", err)
	}
	if gotType != typeName {
		t.Errorf("roundtrip typeName = %q, want %q", gotType, typeName)
	}
	if gotID != id {
		t.Errorf("roundtrip id = %d, want %d", gotID, id)
	}
}

// TestNoteIDFromGID verifies the three shapes a note's global ID takes: a
// note GitLab stores has a number, a note it synthesizes from a resource
// event has a GitLab global ID ending in something else and is reported as
// an event, and a value that is no GitLab global ID at all is neither.
func TestNoteIDFromGID(t *testing.T) {
	tests := []struct {
		name      string
		gid       string
		wantID    int64
		wantEvent bool
	}{
		{name: "a stored note", gid: "gid://gitlab/Note/100", wantID: 100},
		{name: "a weight event", gid: "gid://gitlab/WeightNote/0f3c9a1e5b7d", wantEvent: true},
		{name: "a label event", gid: "gid://gitlab/LabelNote/9a8b7c6d", wantEvent: true},
		{name: "no global ID at all", gid: "not-a-global-id"},
		{name: "empty", gid: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, event := NoteIDFromGID(tt.gid)
			if id != tt.wantID || event != tt.wantEvent {
				t.Errorf("NoteIDFromGID(%q) = (%d, %t), want (%d, %t)", tt.gid, id, event, tt.wantID, tt.wantEvent)
			}
		})
	}
}

// TestGraphQLTopLevelError verifies top-level GraphQL errors are joined into an
// operation-specific error message.
//
// The test covers nil errors, multiple trimmed messages, and blank messages. It
// expects nil for no errors and descriptive fallback text when GitLab returns an
// errors array without useful messages.
func TestGraphQLTopLevelError(t *testing.T) {
	if err := GraphQLTopLevelError("securityAttributeCreate", nil); err != nil {
		t.Fatalf("GraphQLTopLevelError(nil) = %v, want nil", err)
	}

	err := GraphQLTopLevelError("securityAttributeCreate", []GraphQLError{{Message: "first"}, {Message: " second "}})
	if err == nil || !strings.Contains(err.Error(), "securityAttributeCreate GraphQL errors: first; second") {
		t.Fatalf("GraphQLTopLevelError() = %v, want joined messages", err)
	}

	err = GraphQLTopLevelError("securityAttributeCreate", []GraphQLError{{Message: " "}})
	if err == nil || !strings.Contains(err.Error(), "securityAttributeCreate: 1 GraphQL errors with empty messages") {
		t.Fatalf("GraphQLTopLevelError(blank) = %v, want generic error", err)
	}
}

// TestGraphQLPartialPage holds the reading of a page GitLab answered beside
// errors[] or with nodes nulled (issue 1298): a page answered whole has no
// account, a page that still holds a node is answered in part with GitLab's
// errors or the count of nodes it nulled, and a page left with no node is the
// error, GraphQLTopLevelError's own when errors[] explain it.
func TestGraphQLPartialPage(t *testing.T) {
	timeout := []GraphQLError{{Message: "Timeout on Project.vulnerabilities"}}
	tests := []struct {
		name        string
		errors      []GraphQLError
		kept        int
		nulled      int
		wantAccount string
		wantErr     string
	}{
		{name: "a page answered whole", kept: 2},
		{name: "an empty page answered whole", kept: 0},
		{name: "errors beside a page that holds a node", errors: timeout, kept: 1, nulled: 1, wantAccount: "opX GraphQL errors: Timeout on Project.vulnerabilities"},
		{name: "errors beside a page with every node nulled", errors: timeout, nulled: 2, wantErr: "opX GraphQL errors: Timeout on Project.vulnerabilities"},
		{name: "a node nulled with no error", kept: 3, nulled: 1, wantAccount: "opX: GitLab answered 1 of the page's items null with no error"},
		{name: "every node nulled with no error", nulled: 2, wantErr: "opX: GitLab answered 2 of the page's items null with no error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			account, err := GraphQLPartialPage("opX", tt.errors, tt.kept, tt.nulled)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr || account != "" {
					t.Fatalf("GraphQLPartialPage() = %q, %v, want no account and the error %q", account, err, tt.wantErr)
				}
				return
			}
			if err != nil || account != tt.wantAccount {
				t.Fatalf("GraphQLPartialPage() = %q, %v, want %q and no error", account, err, tt.wantAccount)
			}
		})
	}
}

// TestGraphQLPartialPage_ErrorsKeepTheirMessages verifies the error of a page
// with no node left is GraphQLTopLevelError's, which keeps each message apart:
// a refusal GitLab answers in errors[] is read as one only from that error.
func TestGraphQLPartialPage_ErrorsKeepTheirMessages(t *testing.T) {
	_, err := GraphQLPartialPage("opX", []GraphQLError{{Message: "first"}}, 0, 1)
	var topLevel *topLevelGraphQLError
	if !errors.As(err, &topLevel) || len(topLevel.messages) != 1 || topLevel.messages[0] != "first" {
		t.Fatalf("GraphQLPartialPage() error = %#v, want GraphQLTopLevelError's error with its message", err)
	}
}

// TestGraphQLNullEntries_NestedNulls_AreCounted holds the account of nested
// entries GitLab answered null: how many of which, and nothing when it
// answered them all.
func TestGraphQLNullEntries_NestedNulls_AreCounted(t *testing.T) {
	for _, tt := range []struct {
		name   string
		nulled int
		want   string
	}{
		{"none", 0, ""},
		{"two", 2, "opX: GitLab answered 2 of the rule's grants null with no error"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := GraphQLNullEntries("opX", "the rule's grants", tt.nulled); got != tt.want {
				t.Errorf("GraphQLNullEntries() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestHiddenNodes_NullList_CountsAsOne holds what a connection leaves unsaid:
// its null nodes, and a list that is null itself, which an empty one is not.
func TestHiddenNodes_NullList_CountsAsOne(t *testing.T) {
	for _, tt := range []struct {
		name  string
		nodes []*string
		want  int
	}{
		{"null", nil, 1},
		{"empty", []*string{}, 0},
		{"whole", []*string{new("a")}, 0},
		{"two null", []*string{nil, new("a"), nil}, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := HiddenNodes(tt.nodes); got != tt.want {
				t.Errorf("HiddenNodes() = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestGraphQLNullList_SaysWhyOrThatItIsUnknown holds the error of a list
// GitLab answered null: GitLab's own when it gave one, and otherwise that what
// the list holds is unknown.
func TestGraphQLNullList_SaysWhyOrThatItIsUnknown(t *testing.T) {
	if err := GraphQLNullList("opX", "the rules", []GraphQLError{{Message: "Timeout"}}); err == nil || err.Error() != "opX GraphQL errors: Timeout" {
		t.Errorf("GraphQLNullList() beside an error = %v, want GitLab's reason", err)
	}
	const want = "opX: GitLab answered the rules as null with no error, so they are unknown rather than none"
	if err := GraphQLNullList("opX", "the rules", nil); err == nil || err.Error() != want {
		t.Errorf("GraphQLNullList() = %v, want %q", err, want)
	}
}

// TestGraphQLNestedNulls_JoinsTheAccount holds how the entries nested in a
// page's items join the account of the page: beside what it already says,
// alone when it says nothing, and not at all when GitLab's own errors explain
// them.
func TestGraphQLNestedNulls_JoinsTheAccount(t *testing.T) {
	const nested = "opX: GitLab answered 2 of the entries null with no error"
	first := new("first")
	for _, tt := range []struct {
		name    string
		errors  []GraphQLError
		partial string
		nodes   []*string
		want    string
	}{
		{"none", nil, "", []*string{first}, ""},
		{"none beside an account", nil, "opX: a", nil, "opX: a"},
		{"two alone", nil, "", []*string{nil, first, nil}, nested},
		{"two beside an account", nil, "opX: a", []*string{nil, first, nil}, "opX: a; " + nested},
		{"two GitLab explained", []GraphQLError{{Message: "why"}}, "opX: why", []*string{nil, nil}, "opX: why"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := GraphQLNestedNulls("opX", tt.errors, tt.partial, "the entries", NullNodes(tt.nodes)); got != tt.want {
				t.Errorf("GraphQLNestedNulls() = %q, want %q", got, tt.want)
			}
		})
	}
	if got := SumNodes([]*string{nil, first, first}, func(s string) int { return len(s) }); got != 10 {
		t.Errorf("SumNodes() = %d, want the 10 of the two nodes answered", got)
	}
}

// TestPartialPageHint holds the next step a card of a page answered in part
// adds: none for a page answered whole, and one naming the account, escaped
// as the list value it becomes, otherwise.
func TestPartialPageHint(t *testing.T) {
	if got := PartialPageHint(""); got != "" {
		t.Errorf("PartialPageHint(\"\") = %q, want no hint", got)
	}
	want := "GitLab answered this page in part (opX GraphQL errors: a &#124; b), so an item or a field it could not resolve may be missing from it; list again before reading the page as complete"
	if got := PartialPageHint("opX GraphQL errors: a | b"); got != want {
		t.Errorf("PartialPageHint() = %q, want %q", got, want)
	}
}

// TestPartialObjectHint_Account_IsEscapedAndNamed holds the next step the card
// of an object answered beside errors adds: none for one answered whole, and
// one naming the object and the account, escaped as the list value it becomes.
func TestPartialObjectHint_Account_IsEscapedAndNamed(t *testing.T) {
	if got := PartialObjectHint("this state", ""); got != "" {
		t.Errorf("PartialObjectHint(\"\") = %q, want no hint", got)
	}
	want := "GitLab answered this state in part (opX GraphQL errors: a &#124; b), so a field missing from it is unknown rather than empty"
	if got := PartialObjectHint("this state", "opX GraphQL errors: a | b"); got != want {
		t.Errorf("PartialObjectHint() = %q, want %q", got, want)
	}
}

// TestNullEntriesHint_Account_IsEscapedAndNamed holds the next step the card
// of an object with nested entries GitLab answered null adds: none for an
// object answered whole, and one naming the account, escaped as the list value
// it becomes, otherwise.
func TestNullEntriesHint_Account_IsEscapedAndNamed(t *testing.T) {
	if got := NullEntriesHint(""); got != "" {
		t.Errorf("NullEntriesHint(\"\") = %q, want no hint", got)
	}
	want := "opX: a &#124; b, which is how it answers an entry the credential may not read. They are left out here, so do not read what is shown as all there is"
	if got := NullEntriesHint("opX: a | b"); got != want {
		t.Errorf("NullEntriesHint() = %q, want %q", got, want)
	}
}

// TestNodesAnswered holds the reading of a connection's nodes GitLab may
// answer null where it could not resolve one (issue 1298): each node it
// answered is converted in order, each null one is left out and counted, and
// no node at all is an empty page rather than a nil one.
func TestNodesAnswered(t *testing.T) {
	one, two := 1, 2
	tests := []struct {
		name       string
		nodes      []*int
		wantItems  []string
		wantNulled int
	}{
		{name: "no node", nodes: nil, wantItems: []string{}},
		{name: "every node answered", nodes: []*int{&one, &two}, wantItems: []string{"1", "2"}},
		{name: "a node answered null between two", nodes: []*int{&one, nil, &two}, wantItems: []string{"1", "2"}, wantNulled: 1},
		{name: "every node answered null", nodes: []*int{nil, nil}, wantItems: []string{}, wantNulled: 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			items, nulled := NodesAnswered(tt.nodes, func(n int) string { return strconv.Itoa(n) })
			if items == nil || !slices.Equal(items, tt.wantItems) || nulled != tt.wantNulled {
				t.Fatalf("NodesAnswered() = %#v, %d, want %#v, %d", items, nulled, tt.wantItems, tt.wantNulled)
			}
		})
	}
}

// TestGraphQLMutationError verifies mutation-level GraphQL error arrays are
// joined into an operation-specific error message.
//
// The test covers nil mutation errors, multiple trimmed messages, and blank
// messages. This keeps GraphQL mutation handlers from dropping GitLab-provided
// diagnostics or returning empty error text.
func TestGraphQLMutationError(t *testing.T) {
	if err := GraphQLMutationError("securityAttributeCreate", nil); err != nil {
		t.Fatalf("GraphQLMutationError(nil) = %v, want nil", err)
	}

	err := GraphQLMutationError("securityAttributeCreate", []string{"first", " second "})
	if err == nil || !strings.Contains(err.Error(), "securityAttributeCreate mutation errors: first; second") {
		t.Fatalf("GraphQLMutationError() = %v, want joined messages", err)
	}

	err = GraphQLMutationError("securityAttributeCreate", []string{" "})
	if err == nil || !strings.Contains(err.Error(), "securityAttributeCreate mutation errors: 1 errors with empty messages") {
		t.Fatalf("GraphQLMutationError(blank) = %v, want generic error", err)
	}
}

// TestGraphQLPaginationInput_EffectiveFirst verifies that EffectiveFirst applies
// the correct default, minimum, and maximum bounds to the page size. Table-driven
// subtests cover: nil First (returns GraphQLDefaultFirst), explicit value within
// range, value exceeding GraphQLMaxFirst (clamped), zero (clamped to 1), and
// negative (clamped to 1).
func TestGraphQLPaginationInput_EffectiveFirst(t *testing.T) {
	intPtr := func(n int) *int { return new(n) }
	tests := []struct {
		name  string
		input GraphQLPaginationInput
		want  int
	}{
		{"nil defaults to 20", GraphQLPaginationInput{}, GraphQLDefaultFirst},
		{"explicit 50", GraphQLPaginationInput{First: intPtr(50)}, 50},
		{"clamped to max", GraphQLPaginationInput{First: intPtr(200)}, GraphQLMaxFirst},
		{"clamped to min", GraphQLPaginationInput{First: intPtr(0)}, 1},
		{"negative clamped", GraphQLPaginationInput{First: intPtr(-5)}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.input.EffectiveFirst()
			if got != tt.want {
				t.Errorf("EffectiveFirst() = %d, want %d", got, tt.want)
			}
		})
	}
}

// forwardDocument and cursorDocument are the two operation shapes the
// pagination inputs are allowed to run against. Each passes every pagination
// variable it declares to a connection field, which is what the guard demands
// of a real domain document.
const (
	forwardDocument = `query($path: ID!, $first: Int, $after: String) {
  group(fullPath: $path) { labels(first: $first, after: $after) { nodes { id } } }
}`
	cursorDocument = `query($path: ID!, $first: Int, $after: String, $last: Int, $before: String) {
  group(fullPath: $path) {
    labels(first: $first, after: $after, last: $last, before: $before) { nodes { id } }
  }
}`
)

// TestGraphQLPaginationInput_Variables verifies that the forward-only input
// sends first always and after only when the caller supplied one, and that it
// refuses an operation which does not declare both of them. The refusal is the
// point of the signature: a variable an operation omits is discarded by GitLab
// rather than rejected, so the page a caller asked for would arrive as somebody
// else's page with no error anywhere.
func TestGraphQLPaginationInput_Variables(t *testing.T) {
	intPtr := func(n int) *int { return new(n) }

	t.Run("defaults only", func(t *testing.T) {
		v, err := GraphQLPaginationInput{}.Variables(forwardDocument)
		if err != nil {
			t.Fatalf("Variables() error = %v, want nil", err)
		}
		if v["first"] != GraphQLDefaultFirst {
			t.Errorf("first = %v, want %d", v["first"], GraphQLDefaultFirst)
		}
		if _, ok := v["after"]; ok {
			t.Error("after should not be present")
		}
	})

	t.Run("with cursor", func(t *testing.T) {
		v, err := GraphQLPaginationInput{First: intPtr(10), After: "cursor123"}.Variables(forwardDocument)
		if err != nil {
			t.Fatalf("Variables() error = %v, want nil", err)
		}
		if v["first"] != 10 {
			t.Errorf("first = %v, want 10", v["first"])
		}
		if v["after"] != "cursor123" {
			t.Errorf("after = %v, want cursor123", v["after"])
		}
	})

	t.Run("never sends backward variables", func(t *testing.T) {
		v, err := GraphQLPaginationInput{First: intPtr(10), After: "cursor123"}.Variables(cursorDocument)
		if err != nil {
			t.Fatalf("Variables() error = %v, want nil", err)
		}
		assertVariableMap(t, v, map[string]any{"first": 10, "after": "cursor123"})
	})

	t.Run("undeclared after is refused", func(t *testing.T) {
		v, err := GraphQLPaginationInput{}.Variables(`query($first: Int) { group { id } }`)
		if err == nil {
			t.Fatalf("Variables() = %v, want an error naming $after", v)
		}
		if !strings.Contains(err.Error(), "$after") {
			t.Errorf("Variables() error = %v, want it to name $after", err)
		}
	})

	// A page size is on every forward request, so a document may demand it.
	t.Run("non-null first is accepted", func(t *testing.T) {
		document := `query($first: Int!, $after: String) {
  group { labels(first: $first, after: $after) { nodes { id } } }
}`
		if _, err := (GraphQLPaginationInput{}).Variables(document); err != nil {
			t.Errorf("Variables() error = %v, want nil", err)
		}
	})

	t.Run("non-null after is refused", func(t *testing.T) {
		document := `query($first: Int, $after: String!) {
  group { labels(first: $first, after: $after) { nodes { id } } }
}`
		v, err := GraphQLPaginationInput{}.Variables(document)
		if err == nil {
			t.Fatalf("Variables() = %v, want an error naming $after", v)
		}
		if !strings.Contains(err.Error(), "$after") || !strings.Contains(err.Error(), "non-null") {
			t.Errorf("Variables() error = %v, want it to name $after as non-null", err)
		}
	})
}

// TestGraphQLCursorPaginationInput_Resolve verifies the one rule that makes a
// backward request the page the caller asked for: the cursor picks the
// direction, the count only sizes the page, and exactly one of first and last
// reaches GitLab. The pair together is refused rather than reinterpreted,
// because GitLab's keyset connections refuse it too.
func TestGraphQLCursorPaginationInput_Resolve(t *testing.T) {
	intPtr := func(n int) *int { return new(n) }
	tests := []struct {
		name       string
		input      GraphQLCursorPaginationInput
		wantFirst  *int
		wantLast   *int
		wantAfter  string
		wantBefore string
		wantErr    bool
	}{
		{
			name:      "no parameters pages forward at the default size",
			input:     GraphQLCursorPaginationInput{},
			wantFirst: intPtr(GraphQLDefaultFirst),
		},
		{
			name:      "first and after page forward",
			input:     GraphQLCursorPaginationInput{First: intPtr(10), After: "end"},
			wantFirst: intPtr(10),
			wantAfter: "end",
		},
		{
			name:       "last and before page backward",
			input:      GraphQLCursorPaginationInput{Last: intPtr(5), Before: "start"},
			wantLast:   intPtr(5),
			wantBefore: "start",
		},
		{
			name:       "before alone pages backward at the default size",
			input:      GraphQLCursorPaginationInput{Before: "start"},
			wantLast:   intPtr(GraphQLDefaultFirst),
			wantBefore: "start",
		},
		{
			name:       "before sizes the backward page from first",
			input:      GraphQLCursorPaginationInput{First: intPtr(7), Before: "start"},
			wantLast:   intPtr(7),
			wantBefore: "start",
		},
		{
			name:     "last alone pages backward without a cursor",
			input:    GraphQLCursorPaginationInput{Last: intPtr(5)},
			wantLast: intPtr(5),
		},
		{
			name:      "forward size is clamped to the maximum",
			input:     GraphQLCursorPaginationInput{First: intPtr(500)},
			wantFirst: intPtr(GraphQLMaxFirst),
		},
		{
			name:     "backward size is clamped to the maximum",
			input:    GraphQLCursorPaginationInput{Last: intPtr(500)},
			wantLast: intPtr(GraphQLMaxFirst),
		},
		{
			name:     "backward size is clamped to the minimum",
			input:    GraphQLCursorPaginationInput{Last: intPtr(0)},
			wantLast: intPtr(1),
		},
		{
			name:       "backward size taken from first is clamped",
			input:      GraphQLCursorPaginationInput{First: intPtr(-3), Before: "start"},
			wantLast:   intPtr(1),
			wantBefore: "start",
		},
		{
			name:    "first and last together are refused",
			input:   GraphQLCursorPaginationInput{First: intPtr(10), Last: intPtr(5)},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.input.Resolve()
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Resolve() = %+v, want an error", got)
				}
				if !strings.Contains(err.Error(), "first and last cannot be combined") {
					t.Errorf("Resolve() error = %v, want it to name the conflict", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Resolve() error = %v, want nil", err)
			}
			assertPageSize(t, "First", got.First, tt.wantFirst)
			assertPageSize(t, "Last", got.Last, tt.wantLast)
			if got.After != tt.wantAfter {
				t.Errorf("Resolve().After = %q, want %q", got.After, tt.wantAfter)
			}
			if got.Before != tt.wantBefore {
				t.Errorf("Resolve().Before = %q, want %q", got.Before, tt.wantBefore)
			}
		})
	}
}

// assertPageSize compares one resolved page size against what the case wants,
// reporting a nil mismatch in either direction.
func assertPageSize(t *testing.T, field string, got, want *int) {
	t.Helper()
	switch {
	case got == nil && want == nil:
	case got == nil:
		t.Errorf("Resolve().%s = nil, want %d", field, *want)
	case want == nil:
		t.Errorf("Resolve().%s = %d, want it unset so the other direction is the one GitLab sees", field, *got)
	case *got != *want:
		t.Errorf("Resolve().%s = %d, want %d", field, *got, *want)
	}
}

// TestGraphQLCursorPaginationInput_Variables verifies that the bidirectional
// input puts exactly one page size on the wire, and that it refuses a document
// which does not declare every variable it can send. That refusal is the guard
// this type exists for: eight domains published last and before for months
// while their operations declared neither, and every test they had passed,
// because none of them ever paginated backwards.
func TestGraphQLCursorPaginationInput_Variables(t *testing.T) {
	intPtr := func(n int) *int { return new(n) }
	tests := []struct {
		name         string
		input        GraphQLCursorPaginationInput
		document     string
		want         map[string]any
		wantErrParts []string
	}{
		{
			name:     "backward request omits first",
			input:    GraphQLCursorPaginationInput{Last: intPtr(5), Before: "start"},
			document: cursorDocument,
			want:     map[string]any{"last": 5, "before": "start"},
		},
		{
			name:     "forward request omits last",
			input:    GraphQLCursorPaginationInput{First: intPtr(10), After: "end"},
			document: cursorDocument,
			want:     map[string]any{"first": 10, "after": "end"},
		},
		{
			name:     "no parameters page forward at the default size",
			input:    GraphQLCursorPaginationInput{},
			document: cursorDocument,
			want:     map[string]any{"first": GraphQLDefaultFirst},
		},
		{
			name:         "forward-only document is refused",
			input:        GraphQLCursorPaginationInput{},
			document:     forwardDocument,
			wantErrParts: []string{"$last", "$before"},
		},
		{
			name:         "contradictory counts are refused",
			input:        GraphQLCursorPaginationInput{First: intPtr(10), Last: intPtr(5)},
			document:     cursorDocument,
			wantErrParts: []string{"first and last cannot be combined"},
		},
		{
			name:  "non-null declaration of an omitted variable is refused",
			input: GraphQLCursorPaginationInput{},
			document: `query($first: Int!, $after: String, $last: Int, $before: String) {
  group { labels(first: $first, after: $after, last: $last, before: $before) { nodes { id } } }
}`,
			wantErrParts: []string{"$first", "non-null"},
		},
		{
			name:  "non-null declaration with a default is accepted",
			input: GraphQLCursorPaginationInput{Last: intPtr(5), Before: "start"},
			document: `query($first: Int! = 20, $after: String, $last: Int, $before: String) {
  group { labels(first: $first, after: $after, last: $last, before: $before) { nodes { id } } }
}`,
			want: map[string]any{"last": 5, "before": "start"},
		},
		{
			name:  "declared but never passed to a field is refused",
			input: GraphQLCursorPaginationInput{},
			document: `query($first: Int, $after: String, $last: Int, $before: String) {
  group { labels(first: $first, after: $after) { nodes { id } } }
}`,
			wantErrParts: []string{"never passes", "$last", "$before"},
		},
		{
			name:  "a longer variable name does not stand in for a shorter one",
			input: GraphQLCursorPaginationInput{},
			document: `query($first: Int, $after: String, $last: Int, $before: String, $firstOnly: Boolean) {
  group(onlyFirst: $firstOnly) {
    labels(first: $first, after: $after, last: $last, before: $before) { nodes { id } }
  }
}`,
			want: map[string]any{"first": GraphQLDefaultFirst},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.input.Variables(tt.document)
			if len(tt.wantErrParts) > 0 {
				assertErrorNames(t, err, got, tt.wantErrParts)
				return
			}
			if err != nil {
				t.Fatalf("Variables() error = %v, want nil", err)
			}
			assertVariableMap(t, got, tt.want)
		})
	}
}

// assertErrorNames checks that a refused request produced an error naming every
// part the case expects.
func assertErrorNames(t *testing.T, err error, got map[string]any, parts []string) {
	t.Helper()
	if err == nil {
		t.Fatalf("Variables() = %v, want an error", got)
	}
	for _, part := range parts {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("Variables() error = %v, want it to name %s", err, part)
		}
	}
}

// assertVariableMap compares a variable map against the exact set the case
// expects. An extra key is reported as loudly as a wrong value, because the
// defect this guards against is a page request carrying one variable too many.
func assertVariableMap(t *testing.T, got, want map[string]any) {
	t.Helper()
	for key, value := range want {
		if got[key] != value {
			t.Errorf("Variables()[%q] = %v, want %v", key, got[key], value)
		}
	}
	for key, value := range got {
		if _, ok := want[key]; !ok {
			t.Errorf("Variables()[%q] = %v, want it unset for a request in the other direction", key, value)
		}
	}
}

// TestGraphQLDeclarations verifies that the declaration scan reads the
// operation signature and nothing else. It covers the shapes a hand-written
// document in this repository takes, plus the ones that would fool a scan
// looking only for the first closing parenthesis: a parenthesised default
// value, a quoted one containing a parenthesis, and a comment. A leading
// fragment is covered because its selection set would otherwise be read as the
// operation's own, which reports an operation as declaring nothing while it
// visibly declares two variables.
//
// The separator is covered in all three spellings GraphQL accepts (a comma and
// a space, a comma alone, whitespace alone) because the scan resumes from the
// index the definition before it ended on, and only the two with no space to
// spare notice a resumption point one byte out. A name that runs to the end of
// the signature, and a document that ends mid-name, are here because each scan
// reads one byte past the name it is measuring if its bound is wrong. A
// directive on a definition is the one place a parenthesis nests inside the
// signature, so it is the only input that reaches the depth check under the one
// that closes the block.
func TestGraphQLDeclarations(t *testing.T) {
	tests := []struct {
		name     string
		document string
		want     []string
	}{
		{
			name:     "anonymous operation",
			document: `query($first: Int, $after: String) { group { id } }`,
			want:     []string{"first", "after"},
		},
		{
			name:     "named operation",
			document: `query ListEmoji($groupPath: ID!, $first: Int) { group(fullPath: $groupPath) { id } }`,
			want:     []string{"groupPath", "first"},
		},
		{
			name:     "no variables",
			document: `query { currentUser { id } }`,
			want:     nil,
		},
		{
			name:     "shorthand selection set",
			document: `{ currentUser { id } }`,
			want:     nil,
		},
		{
			name:     "mutation",
			document: `mutation($input: CreateInput!) { create(input: $input) { id } }`,
			want:     []string{"input"},
		},
		{
			name:     "parenthesised default value",
			document: `query($filter: Filter = {names: ["a"]}, $first: Int = 20) { group(filter: $filter) { id } }`,
			want:     []string{"filter", "first"},
		},
		{
			name:     "quoted default containing a parenthesis",
			document: `query($search: String = "a)b", $first: Int) { group(search: $search) { id } }`,
			want:     []string{"search", "first"},
		},
		{
			// The comma inside the default list is nested, so it ends neither
			// the definition nor the declaration list.
			name:     "list default holding a comma",
			document: `query($ids: [ID!] = ["a", "b"], $first: Int) { group(ids: $ids) { id } }`,
			want:     []string{"ids", "first"},
		},
		{
			name:     "subscription",
			document: `subscription($id: ID!) { updated(id: $id) { id } }`,
			want:     []string{"id"},
		},
		{
			name:     "quoted default containing an escaped quote",
			document: `query($search: String = "a\")b", $first: Int) { group(search: $search) { id } }`,
			want:     []string{"search", "first"},
		},
		{
			name:     "comment before the signature",
			document: "# lists (everything)\nquery($first: Int) { group { id } }",
			want:     []string{"first"},
		},
		{
			name:     "unbalanced parentheses declare nothing",
			document: `query($first: Int { group { id } }`,
			want:     nil,
		},
		{
			name:     "stray closing parenthesis declares nothing",
			document: `query) { group { id } }`,
			want:     nil,
		},
		{
			name:     "bare dollar sign is not a declaration",
			document: `query($ , $first: Int) { group { id } }`,
			want:     []string{"first"},
		},
		{
			name:     "variable with no type is still a declaration",
			document: `query($first, $after: String) { group(after: $after) { id } }`,
			want:     []string{"first", "after"},
		},
		{
			name: "fragment before the operation",
			document: `fragment Severity on Vulnerability { id severity }
query($first: Int, $after: String) {
  project { vulnerabilities(first: $first, after: $after) { nodes { ...Severity } } }
}`,
			want: []string{"first", "after"},
		},
		{
			name: "fragment holding a brace-laden default and a comment",
			document: `# a fragment first (deliberately)
fragment Names on Group { name(format: "a{b}") }
mutation($input: CreateInput! = {names: ["a"]}) { create(input: $input) { id } }`,
			want: []string{"input"},
		},
		{
			name:     "fragments alone declare nothing",
			document: `fragment Severity on Vulnerability { id severity }`,
			want:     nil,
		},
		{
			name:     "comment between the keyword and the signature",
			document: "query # which page (of many)\n($first: Int, $after: String) { group(after: $after) { id } }",
			want:     []string{"first", "after"},
		},
		{
			name: "fragment holding an escaped quote before the operation",
			document: `fragment Names on Group { name(format: "a\")b") }
query($first: Int, $after: String) { group(after: $after) { ...Names } }`,
			want: []string{"first", "after"},
		},
		{
			name:     "definitions separated by a comma alone",
			document: `query($first: Int,$after: String) { group(after: $after) { id } }`,
			want:     []string{"first", "after"},
		},
		{
			name:     "definitions separated by a space alone",
			document: `query($first: Int $after: String) { group(after: $after) { id } }`,
			want:     []string{"first", "after"},
		},
		{
			name:     "untyped variable closes the signature",
			document: `query($after: String, $first) { group(after: $after) { id } }`,
			want:     []string{"after", "first"},
		},
		{
			name:     "directive on a variable definition",
			document: `query($first: Int @dir(reason: "x"), $after: String) { group(after: $after) { id } }`,
			want:     []string{"first", "after"},
		},
		{
			name:     "a document ending mid-name declares nothing",
			document: `fragment Severity on Vulnerability`,
			want:     nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := graphQLDeclarations(tt.document)
			if len(got) != len(tt.want) {
				t.Fatalf("graphQLDeclarations() = %v, want %v", got, tt.want)
			}
			for _, name := range tt.want {
				if _, ok := got[name]; !ok {
					t.Errorf("graphQLDeclarations() = %v, want it to contain %q", got, name)
				}
			}
		})
	}
}

// TestRequireGraphQLVariables_FragmentReference verifies that a variable the
// operation declares and only a fragment spends counts as passed to a field.
//
// The body the reference is looked for in is the whole document around the
// definitions rather than the text after them, because a fragment placed
// before the operation is the only place such a reference appears.
func TestRequireGraphQLVariables_FragmentReference(t *testing.T) {
	document := `fragment Page on LabelConnection { nodes { id } }
query($first: Int, $after: String, $last: Int, $before: String) {
  group {
    labels(first: $first, after: $after, last: $last, before: $before) { ...Page }
  }
}`
	if _, err := (GraphQLCursorPaginationInput{}).Variables(document); err != nil {
		t.Errorf("Variables() error = %v, want nil for a fragment-prefixed document", err)
	}
}

// TestRequireGraphQLVariables_CommentsAreNotCode verifies that a variable named
// only in a comment counts neither as declared nor as passed to a field.
//
// A note about pagination somebody has not written yet is the likeliest comment
// to appear in one of these documents, and reading it as code would have the
// guard approve exactly the shape it exists to refuse. The forward set stays
// satisfied by the same document, which is what proves the comment was removed
// rather than the whole definition block discarded.
func TestRequireGraphQLVariables_CommentsAreNotCode(t *testing.T) {
	document := `query($projectPath: ID!, $first: Int, $after: String
  # backward pagination would be $last: Int, $before: String
) {
  project(fullPath: $projectPath) {
    # someday pass $last and $before to this connection
    labels(first: $first, after: $after) { nodes { id } }
  }
}`
	if _, err := (GraphQLCursorPaginationInput{}).Variables(document); err == nil {
		t.Error("Variables() error = nil, want a refusal for variables named only in comments")
	}
	if _, err := (GraphQLPaginationInput{}).Variables(document); err != nil {
		t.Errorf("Variables() error = %v, want nil for the forward set the document really declares", err)
	}
}

// TestStripGraphQLComments verifies that a comment is blanked without moving
// anything after it, and that a number sign inside a string literal is text.
func TestStripGraphQLComments(t *testing.T) {
	for _, tc := range []struct {
		name     string
		document string
		want     string
	}{
		{name: "comment to end of line", document: "a # b\nc", want: "a    \nc"},
		{name: "number sign in a string", document: `x(s: "a # b") y`, want: `x(s: "a # b") y`},
		{name: "escaped quote before a comment", document: `x(s: "a\"b") # c`, want: `x(s: "a\"b")    `},
		{name: "no comment", document: "query($a: Int) { b }", want: "query($a: Int) { b }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := stripGraphQLComments(tc.document)
			if got != tc.want {
				t.Errorf("stripGraphQLComments() = %q, want %q", got, tc.want)
			}
			if len(got) != len(tc.document) {
				t.Errorf("length changed: got %d, want %d", len(got), len(tc.document))
			}
		})
	}
}

// TestGraphQLVariableBlock verifies that the signature scan returns exactly the
// text between the parentheses, and exactly the document around them.
//
// Both halves are asserted whole rather than searched, because every way this
// scan can be off is off by a byte or two: a block that starts a byte early
// carries the operation name into the definitions, and a body that ends a byte
// late or begins a byte early splices a name across the seam the definitions
// left behind. Either produces a declaration map that still looks right for
// every document in this repository, which is how such a slip would ship.
func TestGraphQLVariableBlock(t *testing.T) {
	tests := []struct {
		name      string
		document  string
		wantBlock string
		wantRest  string
		wantOK    bool
	}{
		{
			name:      "named operation",
			document:  `query Q($first: Int) { x }`,
			wantBlock: `$first: Int`,
			wantRest:  "query Q\n { x }",
			wantOK:    true,
		},
		{
			name:      "anonymous operation",
			document:  `query($first: Int) { x }`,
			wantBlock: `$first: Int`,
			wantRest:  "query\n { x }",
			wantOK:    true,
		},
		{
			name:      "directive nests a parenthesis inside the signature",
			document:  `query($f: Int @dir(reason: "x")) { y }`,
			wantBlock: `$f: Int @dir(reason: "x")`,
			wantRest:  "query\n { y }",
			wantOK:    true,
		},
		{
			name: "fragment before the operation stays in the body",
			document: `fragment Page on LabelConnection { nodes { id } }
query($after: String) { group { labels(after: $after) { ...Page } } }`,
			wantBlock: `$after: String`,
			wantRest: `fragment Page on LabelConnection { nodes { id } }
query
 { group { labels(after: $after) { ...Page } } }`,
			wantOK: true,
		},
		{
			name:     "operation with no signature",
			document: `query { currentUser { id } }`,
			wantOK:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			block, rest, ok := graphQLVariableBlock(tt.document)
			if ok != tt.wantOK {
				t.Fatalf("graphQLVariableBlock() ok = %v, want %v", ok, tt.wantOK)
			}
			if block != tt.wantBlock {
				t.Errorf("graphQLVariableBlock() block = %q, want %q", block, tt.wantBlock)
			}
			if rest != tt.wantRest {
				t.Errorf("graphQLVariableBlock() rest = %q, want %q", rest, tt.wantRest)
			}
		})
	}
}

// TestReferencesGraphQLVariable verifies that a variable counts as passed to a
// field only where its whole name appears, wherever in the body that is.
//
// The two ends of the body are the cases worth pinning. A reference that opens
// the body is the first thing the search finds, at offset zero, which a scan
// that reads "found at the start" as "not found" would report as a variable
// nobody spends; a reference that closes it has no byte after it to inspect,
// which is the read the length check exists to prevent. The prefix cases are
// what the whole-name rule is for: $first must not be answered for by
// $firstParent, and must still be found when both are there.
func TestReferencesGraphQLVariable(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{name: "the body begins with the reference", body: "$first: Int", want: true},
		{name: "the body ends with the reference", body: "query\n { group { labels(first: $first", want: true},
		{name: "a longer name is not the variable", body: "{ commits(firstParent: $firstParent) }", want: false},
		{name: "the variable follows a longer name", body: "{ commits(firstParent: $firstParent, first: $first) }", want: true},
		{name: "no reference at all", body: "query\n { group { labels { nodes { id } } } }", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := referencesGraphQLVariable(tt.body, "first"); got != tt.want {
				t.Errorf("referencesGraphQLVariable(%q, \"first\") = %v, want %v", tt.body, got, tt.want)
			}
		})
	}
}

// TestIsGraphQLNameByte verifies that every character a GraphQL name may carry
// after its first is accepted and every adjacent one is refused.
//
// The table names the boundary characters themselves ('0', '9', 'a', 'z', 'A',
// 'Z' and the underscore) and the codepoints immediately outside each range,
// because this predicate decides where a name ends: accepting one character too
// many merges a variable with the punctuation after it, and one too few splits
// $first9 in two and lets $first answer for it.
func TestIsGraphQLNameByte(t *testing.T) {
	tests := []struct {
		name string
		c    byte
		want bool
	}{
		{name: "underscore", c: '_', want: true},
		{name: "first digit", c: '0', want: true},
		{name: "last digit", c: '9', want: true},
		{name: "first lowercase letter", c: 'a', want: true},
		{name: "last lowercase letter", c: 'z', want: true},
		{name: "first uppercase letter", c: 'A', want: true},
		{name: "last uppercase letter", c: 'Z', want: true},
		{name: "below the digits", c: '/', want: false},
		{name: "above the digits", c: ':', want: false},
		{name: "below the uppercase letters", c: '@', want: false},
		{name: "above the uppercase letters", c: '[', want: false},
		{name: "below the lowercase letters", c: '`', want: false},
		{name: "above the lowercase letters", c: '{', want: false},
		{name: "dollar sign", c: '$', want: false},
		{name: "hyphen", c: '-', want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isGraphQLNameByte(tt.c); got != tt.want {
				t.Errorf("isGraphQLNameByte(%q) = %v, want %v", tt.c, got, tt.want)
			}
		})
	}
}

// TestFormatGraphQLPagination_NamesOnlyThePagesThereAre verifies the whole
// summary line rather than a substring of it.
//
// "no more pages" is written only when there is neither a next page nor a
// previous one, and a substring assertion cannot see it being written beside a
// cursor: a page that offers a next cursor and also says there are no more
// pages contradicts itself, and the contradiction is invisible to a test that
// only looks for the cursor.
func TestFormatGraphQLPagination_NamesOnlyThePagesThereAre(t *testing.T) {
	tests := []struct {
		name  string
		p     GraphQLPaginationOutput
		shown int
		want  string
	}{
		{
			name:  "next page only",
			p:     GraphQLPaginationOutput{HasNextPage: true, EndCursor: "cur1"},
			shown: 10,
			want:  "Showing 10 items | next page cursor: `cur1`",
		},
		{
			name:  "previous page only",
			p:     GraphQLPaginationOutput{HasPreviousPage: true, StartCursor: "cur0"},
			shown: 5,
			want:  "Showing 5 items | prev page cursor: `cur0`",
		},
		{
			name:  "both directions",
			p:     GraphQLPaginationOutput{HasNextPage: true, HasPreviousPage: true, EndCursor: "e", StartCursor: "s"},
			shown: 20,
			want:  "Showing 20 items | next page cursor: `e` | prev page cursor: `s`",
		},
		{
			name:  "neither direction",
			p:     GraphQLPaginationOutput{},
			shown: 3,
			want:  "Showing 3 items | no more pages",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatGraphQLPagination(tt.p, tt.shown); got != tt.want {
				t.Errorf("FormatGraphQLPagination() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestPageInfoToOutput verifies that PageInfoToOutput maps all fields from a
// GraphQLRawPageInfo to a GraphQLPaginationOutput correctly. It asserts that
// HasNextPage, HasPreviousPage, EndCursor, and StartCursor are transferred
// without modification.
func TestPageInfoToOutput(t *testing.T) {
	raw := GraphQLRawPageInfo{
		HasNextPage:     true,
		HasPreviousPage: false,
		EndCursor:       "abc123",
		StartCursor:     "xyz789",
	}
	out := PageInfoToOutput(raw)
	if !out.HasNextPage {
		t.Error("HasNextPage should be true")
	}
	if out.HasPreviousPage {
		t.Error("HasPreviousPage should be false")
	}
	if out.EndCursor != "abc123" {
		t.Errorf("EndCursor = %q, want %q", out.EndCursor, "abc123")
	}
	if out.StartCursor != "xyz789" {
		t.Errorf("StartCursor = %q, want %q", out.StartCursor, "xyz789")
	}
}

// TestFormatGraphQLPagination verifies that FormatGraphQLPagination produces
// correct Markdown pagination summaries. Table-driven subtests cover: has-next
// page (EndCursor shown), has-previous page (StartCursor shown), last page
// (no cursors), and empty pagination. Each subtest asserts that the output
// contains the expected substring.
func TestFormatGraphQLPagination(t *testing.T) {
	tests := []struct {
		name    string
		p       GraphQLPaginationOutput
		shown   int
		wantSub string
	}{
		{
			"has next page",
			GraphQLPaginationOutput{HasNextPage: true, EndCursor: "cur1"},
			10,
			"next page cursor: `cur1`",
		},
		{
			"has previous page",
			GraphQLPaginationOutput{HasPreviousPage: true, StartCursor: "cur0"},
			5,
			"prev page cursor: `cur0`",
		},
		{
			"no more pages",
			GraphQLPaginationOutput{},
			3,
			"no more pages",
		},
		{
			"both directions",
			GraphQLPaginationOutput{HasNextPage: true, HasPreviousPage: true, EndCursor: "e", StartCursor: "s"},
			20,
			"next page cursor: `e`",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatGraphQLPagination(tt.p, tt.shown)
			if !strings.Contains(got, tt.wantSub) {
				t.Errorf("FormatGraphQLPagination() = %q, want substring %q", got, tt.wantSub)
			}
		})
	}
}

// TestForwardPageInfoToOutput verifies that the forward-only conversion
// carries the next-page half through unchanged. The raw type it converts holds
// nothing else, which is the whole reason the type exists: GitLab's keyset
// connections report a previous page even where the field refuses before and
// last, and a tool with no before parameter must neither pass that cursor on
// nor decode it into a field its document never fills.
func TestForwardPageInfoToOutput(t *testing.T) {
	got := ForwardPageInfoToOutput(GraphQLRawForwardPageInfo{HasNextPage: true, EndCursor: "end"})
	want := GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "end"}
	if got != want {
		t.Errorf("ForwardPageInfoToOutput() = %+v, want %+v", got, want)
	}
}

// TestFormatGraphQLForwardPagination verifies that the forward-only summary
// line names the next page when there is one and says there are no more pages
// otherwise, never a previous page.
func TestFormatGraphQLForwardPagination(t *testing.T) {
	tests := []struct {
		name    string
		p       GraphQLForwardPaginationOutput
		shown   int
		wantSub string
	}{
		{"has next page", GraphQLForwardPaginationOutput{HasNextPage: true, EndCursor: "cur1"}, 10, "next page cursor: `cur1`"},
		{"no more pages", GraphQLForwardPaginationOutput{}, 3, "no more pages"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatGraphQLForwardPagination(tt.p, tt.shown)
			if !strings.Contains(got, tt.wantSub) {
				t.Errorf("FormatGraphQLForwardPagination() = %q, want substring %q", got, tt.wantSub)
			}
			if strings.Contains(got, "prev page cursor") {
				t.Errorf("FormatGraphQLForwardPagination() = %q, want no previous page", got)
			}
		})
	}
}

// TestMergeVariables verifies map merging with override behavior.
func TestMergeVariables(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		result := MergeVariables()
		if len(result) != 0 {
			t.Errorf("expected empty map, got %v", result)
		}
	})

	t.Run("single map", func(t *testing.T) {
		result := MergeVariables(map[string]any{"a": 1})
		if result["a"] != 1 {
			t.Errorf("a = %v, want 1", result["a"])
		}
	})

	t.Run("override", func(t *testing.T) {
		result := MergeVariables(
			map[string]any{"a": 1, "b": 2},
			map[string]any{"b": 3, "c": 4},
		)
		if result["a"] != 1 {
			t.Errorf("a = %v, want 1", result["a"])
		}
		if result["b"] != 3 {
			t.Errorf("b = %v, want 3 (override)", result["b"])
		}
		if result["c"] != 4 {
			t.Errorf("c = %v, want 4", result["c"])
		}
	})
}

// TestGraphQLTopLevelError_UndefinedField_IsToldApart verifies that a document
// refused for naming a field the instance does not have is told from any other
// refusal, by the code GitLab sends rather than by its words, and that its
// text stays GitLab's own.
func TestGraphQLTopLevelError_UndefinedField_IsToldApart(t *testing.T) {
	tests := []struct {
		name string
		body string
		want bool
	}{
		{"the field's code beside another refusal", `[{"message":"first"},{"message":"Field 'x' doesn't exist","extensions":{"code":"undefinedField"}}]`, true},
		{"the field's code before another refusal", `[{"message":"Field 'x' doesn't exist","extensions":{"code":"undefinedField"}},{"message":"second"}]`, true},
		{"the field's code with no message", `[{"message":"","extensions":{"code":"undefinedField"}}]`, true},
		{"another code", `[{"message":"Field 'x' doesn't exist","extensions":{"code":"argumentNotAccepted"}}]`, false},
		{"the words with no code", `[{"message":"Field 'x' doesn't exist on type 'Y' undefinedField"}]`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var refused []GraphQLError
			if err := json.Unmarshal([]byte(tt.body), &refused); err != nil {
				t.Fatalf("decode: %v", err)
			}
			err := fmt.Errorf("wrapped: %w", GraphQLTopLevelError("op", refused))
			if got := errors.Is(err, ErrGraphQLFieldNotServed); got != tt.want {
				t.Errorf("errors.Is(%v, ErrGraphQLFieldNotServed) = %v, want %v", err, got, tt.want)
			}
			if errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("errors.Is(%v, errors.ErrUnsupported) = true, want it to be no error but the one it names", err)
			}
		})
	}
}
