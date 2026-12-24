// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"slices"
	"testing"
)

// trimmedListDocument is a document written the way [TrimGraphQLDocument]
// reads one: a variable and an argument to a line, and each optional part of
// the selection behind an include flag of its own.
const trimmedListDocument = `query(
  $path: ID!
  $first: Int
  $severity: [Severity!]
  $sort: Sort = NEWEST
  $withDue: Boolean = false
  $withRef: Boolean = false
) {
  project(fullPath: $path) {
    items(
      first: $first
      severity: $severity
      sort: $sort
    ) {
      nodes {
        id
        dueDate @include(if: $withDue)
        ref @include(if: $withRef) {
          name
          owner { id
          }
        }
        author @include(if: $withRef) { id }
        title
      }
    }
  }
}`

// TestTrimGraphQLDocument_KeepsOnlyWhatTheCallSends verifies the document a
// call puts on the wire names the variables it was given, the arguments that
// spend them and the optional selections it asked for, and nothing else but
// the variables that have a default or need a value. A GitLab older than an
// argument or a field refuses the whole document that names it, so a name left
// behind by an unset input would stop the call on every such instance.
func TestTrimGraphQLDocument_KeepsOnlyWhatTheCallSends(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		document  string
		variables map[string]any
		include   []string
		want      string
	}{
		{
			name:      "nothing optional given",
			document:  trimmedListDocument,
			variables: map[string]any{"path": "g/p"},
			want: `query(
  $path: ID!
  $sort: Sort = NEWEST
) {
  project(fullPath: $path) {
    items(
      sort: $sort
    ) {
      nodes {
        id
        title
      }
    }
  }
}`,
		},
		{
			name:      "one argument and one block given",
			document:  trimmedListDocument,
			variables: map[string]any{"path": "g/p", "severity": []string{"HIGH"}},
			include:   []string{"withRef"},
			want: `query(
  $path: ID!
  $severity: [Severity!]
  $sort: Sort = NEWEST
) {
  project(fullPath: $path) {
    items(
      severity: $severity
      sort: $sort
    ) {
      nodes {
        id
        ref {
          name
          owner { id
          }
        }
        author { id }
        title
      }
    }
  }
}`,
		},
		{
			name:      "a scalar field and a variable with a default given",
			document:  trimmedListDocument,
			variables: map[string]any{"path": "g/p", "first": 20, "sort": "OLDEST"},
			include:   []string{"withDue"},
			want: `query(
  $path: ID!
  $first: Int
  $sort: Sort = NEWEST
) {
  project(fullPath: $path) {
    items(
      first: $first
      sort: $sort
    ) {
      nodes {
        id
        dueDate
        title
      }
    }
  }
}`,
		},
		{
			name:     "a required variable left out stays, for GitLab to refuse",
			document: "query(\n  $path: ID!\n) {\n  project(\n    fullPath: $path\n  ) { id }\n}",
			want:     "query(\n  $path: ID!\n) {\n  project(\n    fullPath: $path\n  ) { id }\n}",
		},
		{
			name:     "a variable left out with a default is sent the default",
			document: `query($p: ID! = "g/p", $q: ID = "g/q", $n: Int = 5, $m: Int) { project(fullPath: $p) { items(first: $n, last: $m) { id } } other: project(fullPath: $q) { id } }`,
			want:     `query($p: ID! = "g/p", $q: ID = "g/q", $n: Int = 5) { project(fullPath: $p) { items(first: $n) { id } } other: project(fullPath: $q) { id } }`,
		},
		{
			name:     "an argument whose variable nothing declares stays, for GitLab to refuse",
			document: "query { items(first: $first) { id } }",
			want:     "query { items(first: $first) { id } }",
		},
		{
			name:     "an operation left with no variable declares none",
			document: "query(\n  $first: Int\n) {\n  items(\n    first: $first\n  ) { id }\n}",
			want:     "query {\n  items { id }\n}",
		},
		{
			name:     "a document with nothing optional is sent as written",
			document: "query { currentUser { id } }",
			want:     "query { currentUser { id } }",
		},
		{
			name:     "a parenthesis nothing opened stays, for GitLab to refuse",
			document: ") {\n  currentUser { id }\n}",
			want:     ") {\n  currentUser { id }\n}",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := TrimGraphQLDocument(testCase.document, testCase.variables, testCase.include...)
			if got != testCase.want {
				t.Errorf("TrimGraphQLDocument() =\n%s\nwant\n%s", got, testCase.want)
			}
		})
	}
}

// TestTrimGraphQLDocument_AnyLayout_LeavesAValidDocument verifies the trimming
// reads GraphQL rather than a layout of it: commas and blanks mean nothing, a
// comment and a string hold no GraphQL, and what is left never spends a
// variable it does not declare, declares one it does not spend, or keeps empty
// parentheses or an empty selection set. GitLab refuses a document that does
// any of those, whoever asked for what.
func TestTrimGraphQLDocument_AnyLayout_LeavesAValidDocument(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		document  string
		variables map[string]any
		include   []string
		want      string
	}{
		{
			name:     "a comma after the argument",
			document: "query(\n  $first: Int,\n) {\n  items(\n    first: $first,\n  ) { id }\n}",
			want:     "query {\n  items { id }\n}",
		},
		{
			name:     "blanks and a comment after the argument",
			document: "query($a: Int, $b: Int) {\n  items(\n    a: $a  \n    b: $b, # the page\n    c: 1\n  ) { id }\n}",
			want:     "query {\n  items(\n    c: 1\n  ) { id }\n}",
		},
		{
			name:     "blank lines and a comment between the parentheses",
			document: "query(\n  $first: Int\n\n) {\n  items(\n    # the page\n    first: $first\n\n  ) { id }\n}",
			want:     "query {\n  items { id }\n}",
		},
		{
			name:     "definitions spelled with blanks, commas and comments",
			document: "query($ a: , Int !, $ # the list\n b: [ Int ! , ] ! $c :[Int!]$d: Int, = 1 @d(x: 2) $e: Int @d(x: 3)) { items(a: $a, b: $b, c: $c, d: $ d, e: $e) { id } }",
			want:     "query($ a: , Int !, $ # the list\n b: [ Int ! , ] !$d: Int, = 1 @d(x: 2)) { items(a: $a, b: $b, d: $ d) { id } }",
		},
		{
			name:     "a variable declared after the fragment that spends it",
			document: "fragment F on User { items(a: $a, b: $b) { id } }\nquery($a: Int!, $b: Int) { me { ...F } }",
			want:     "fragment F on User { items(a: $a) { id } }\nquery($a: Int!) { me { ...F } }",
		},
		{
			name:      "the first of the arguments on a line",
			document:  `query($a: Int, $b: Int) { items(a: $a, b: $b) { id } }`,
			variables: map[string]any{"b": 1},
			want:      `query($b: Int) { items(b: $b) { id } }`,
		},
		{
			name:      "the one between two others on a line",
			document:  `query($a: Int, $b: Int, $c: Int) { items(a: $a, b: $b, c: $c) { id } }`,
			variables: map[string]any{"a": 1, "c": 1},
			want:      `query($a: Int, $c: Int) { items(a: $a, c: $c) { id } }`,
		},
		{
			name:     "two of them side by side",
			document: `query($a: Int, $b: Int) { items(a: $a, b: $b, c: -1.5e+3) { id } }`,
			want:     `query { items(c: -1.5e+3) { id } }`,
		},
		{
			name:      "a list a line ends in the middle of",
			document:  "query($a: Int\n  $b: Int) {\n  items(a: $a\n    b: $b) { id }\n}",
			variables: map[string]any{"b": 1},
			want:      "query(\n  $b: Int) {\n  items(\n    b: $b) { id }\n}",
		},
		{
			name:     "nothing between two names but what goes",
			document: `query($a: Int, $f: Boolean = false) { items { id(a: $a)name @include(if: $f)title iid } }`,
			include:  []string{"f"},
			want:     `query { items { id name title iid } }`,
		},
		{
			name:     "the first selection of a line",
			document: "query($f: Boolean = false) {\n  a @include(if: $f) b\n  c { d @include(if: $f), e }\n}",
			want:     "query {\n  b\n  c { e }\n}",
		},
		{
			name:     "a directive in a comment is not one",
			document: "query($x: Int) {\n  # note: @include(if: $x) is not used here\n  items(\n    x: $x\n  ) { id }\n}",
			variables: map[string]any{
				"x": 1,
			},
			want: "query($x: Int) {\n  # note: @include(if: $x) is not used here\n  items(\n    x: $x\n  ) { id }\n}",
		},
		{
			name:      "a directive in a string is not one",
			document:  "query($x: Int) {\n  items(\n    title: \"a \\\" @include(if: $x) {\"\n    x: $x\n  ) { id }\n}",
			variables: map[string]any{"x": 1},
			want:      "query($x: Int) {\n  items(\n    title: \"a \\\" @include(if: $x) {\"\n    x: $x\n  ) { id }\n}",
		},
		{
			name:     "braces and quotes in a block string are not GraphQL",
			document: "query($x: Int) {\n  items(text: \"\"\"\n    } \" x: $x\n    \\\"\"\" )\n  \"\"\", empty: \"\", x: $x) { id }\n}",
			want:     "query {\n  items(text: \"\"\"\n    } \" x: $x\n    \\\"\"\" )\n  \"\"\", empty: \"\") { id }\n}",
		},
		{
			name:     "a brace in a comment closes nothing",
			document: "query($f: Boolean = false) {\n  project(path: \"}\") @include(if: $f) {\n    # }\n    name\n  }\n  currentUser { id }\n}",
			want:     "query {\n  currentUser { id }\n}",
		},
		{
			name:      "a variable only a selection taken out spends",
			document:  "query(\n  $path: ID!\n  $first: Int\n  $f: Boolean = false\n) {\n  currentUser { id }\n  project(path: $path) @include(if: $f) {\n    items(\n      first: $first\n    ) { id }\n  }\n}",
			variables: map[string]any{"path": "g/p", "first": 20},
			want:      "query {\n  currentUser { id }\n}",
		},
		{
			name:     "a selection set every field of which goes",
			document: "query($f: Boolean = false) {\n  currentUser {\n    name @include(if: $f)\n    items @include(if: $f) { id }\n  }\n}",
			want:     "query {\n  currentUser {\n    __typename\n  }\n}",
		},
		{
			name:     "an operation every field of which goes",
			document: "query($first: Int, $f: Boolean = false) {\n  currentUser @include(if: $f) {\n    items(first: $first) { name @include(if: $f) }\n  }\n}",
			want:     "query {\n  __typename\n}",
		},
		{
			name:      "a directive spelled with blanks beside another",
			document:  "query($f: Boolean = false, $s: Boolean!) {\n  a @skip(if: $s) @include ( if : $f ) @client { b }\n  c @include(if: true)\n}",
			variables: map[string]any{"s": true},
			include:   []string{"f"},
			want:      "query($s: Boolean!) {\n  a @skip(if: $s) @client { b }\n  c @include(if: true)\n}",
		},
		{
			name:      "a variable a list or a directive spends stays declared",
			document:  `query($a: Int, $s: Boolean = false) { items(ids: [1, $a, {b: $a, c: 2}], at: {b: $a}) { id @skip(if: $s) } }`,
			variables: map[string]any{},
			want:      `query($a: Int, $s: Boolean = false) { items(ids: [1, $a, {c: 2}], at: {}) { id @skip(if: $s) } }`,
		},
		{
			name:     "fragments, aliases and directives of the definitions",
			document: "fragment F on User @d(a: [1]) { id }\nquery Q($a: [Int!] = [1] @d(a: 1), $b: Int, $f: Boolean = false) @d(a: {b: 1}) {\n  me: currentUser { ...F ... on User @include(if: $f) { name } ... @include(if: $f) { title } ... { iid } ...G @include(if: $f) }\n  all: items(a: $a, b: $b) { id }\n}",
			variables: map[string]any{
				"a": []int{1},
			},
			want: "fragment F on User @d(a: [1]) { id }\nquery Q($a: [Int!] = [1] @d(a: 1)) @d(a: {b: 1}) {\n  me: currentUser { ...F ... { iid } }\n  all: items(a: $a) { id }\n}",
		},
		{
			name:     "a selection taken out of the last line",
			document: "query($f: Boolean = false) { a\n b @include(if: $f)",
			want:     "query { a\n",
		},
		{
			name:     "a byte order mark is a blank",
			document: "\uFEFFquery($n:Int) { projects(first:\uFEFF$n) { nodes { id } } }",
			want:     "\uFEFFquery { projects { nodes { id } } }",
		},
		{
			name:     "byte order marks around what goes",
			document: "query($n: Int, $f: Boolean = false) {\n  a(\uFEFFn: $n\uFEFF, m: 1)\n\uFEFF  b @include(if: $f)\uFEFF # the last\n  c\n}",
			want:     "query {\n  a(\uFEFFm: 1)\n  c\n}",
		},
		{
			name:     "a carriage return ends a comment",
			document: "query($p:ID!) { #note\r project(fullPath:$p){id} }",
			want:     "query($p:ID!) { #note\r project(fullPath:$p){id} }",
		},
		{
			name:     "a carriage return ends the comment after what goes",
			document: "query($f: Boolean = false) {\n  a @include(if: $f) #x\r  b\n}",
			want:     "query {\n  b\n}",
		},
		{
			name:     "lines that end at a carriage return",
			document: "query($n: Int, $f: Boolean = false) {\r  a @include(if: $f)\r  b(\r    n: $n # the page\r    m: 1\r  )\r}",
			want:     "query {\r  b(\r    m: 1\r  )\r}",
		},
		{
			name:     "lines that end at a carriage return and a line feed",
			document: "query($n: Int, $f: Boolean = false) {\r\n  a @include(if: $f)\r\n  b(\r\n    n: $n # the page\r\n    m: 1\r\n  )\r\n}",
			want:     "query {\r\n  b(\r\n    m: 1\r\n  )\r\n}",
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			got := TrimGraphQLDocument(testCase.document, testCase.variables, testCase.include...)
			if got != testCase.want {
				t.Errorf("TrimGraphQLDocument() =\n%s\nwant\n%s", got, testCase.want)
			}
		})
	}
}

// TestGraphQLTokens_EachKindOfToken_IsReadWhole verifies where each token ends.
// A number or a string read as several would have the arguments after it read
// from the wrong one, and a comment read as a token would be read as GraphQL.
func TestGraphQLTokens_EachKindOfToken_IsReadWhole(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		document string
		want     []string
	}{
		{name: "nothing", document: " \t\r\n,\uFEFF", want: nil},
		{name: "names and punctuators", document: "a_1:$B!&|=@é", want: []string{"a_1", ":", "$", "B", "!", "&", "|", "=", "@", "\xc3", "\xa9"}},
		{name: "numbers", document: "0.5 9.5 -12 1.5e+3 -2E-4x/3", want: []string{"0.5", "9.5", "-12", "1.5e+3", "-2E-4x", "/", "3"}},
		{name: "a name before dots", document: "id...F -...", want: []string{"id", "...", "F", "-..."}},
		{name: "dots", document: "...on . ..", want: []string{"...", "on", ".", ".", "."}},
		{name: "a comment before a line", document: "a#b \"\nc", want: []string{"a", "c"}},
		{name: "a comment before a carriage return", document: "a#b \"\uFEFF\rc#\r\nd", want: []string{"a", "c", "d"}},
		{name: "a comment at the end", document: "a # b", want: []string{"a"}},
		{name: "a byte order mark between tokens", document: "a\uFEFFb:\uFEFF1\uFEFF\"\"", want: []string{"a", "b", ":", "1", `""`}},
		{name: "half a byte order mark", document: "a\xef\xbb", want: []string{"a", "\xef", "\xbb"}},
		{name: "marks and carriage returns in strings", document: "\"\uFEFF#\" \"\"\"\uFEFF#\r,\"\"\"\rb", want: []string{"\"\uFEFF#\"", "\"\"\"\uFEFF#\r,\"\"\"", "b"}},
		{name: "strings", document: `"" "a\"b" "\\"c`, want: []string{`""`, `"a\"b"`, `"\\"`, "c"}},
		{name: "a string nothing closes", document: `a "b c`, want: []string{"a", `"b c`}},
		{name: "a string cut at an escape", document: `a "b\`, want: []string{"a", `"b\`}},
		{name: "block strings", document: `"""""" """a "b" \""" c""" d`, want: []string{`""""""`, `"""a "b" \""" c"""`, "d"}},
		{name: "a block string nothing closes", document: `a """b" \""" c`, want: []string{"a", `"""b" \""" c`}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var got []string
			for _, token := range graphQLTokens(testCase.document) {
				got = append(got, testCase.document[token.start:token.end])
			}
			if !slices.Equal(got, testCase.want) {
				t.Errorf("graphQLTokens(%q) = %q, want %q", testCase.document, got, testCase.want)
			}
		})
	}
}

// TestTrimGraphQLDocument_ADocumentCutShort_EndsTheReading verifies a document
// that is not GraphQL is read to its end rather than past it or for ever: the
// schema gates refuse one before it ships, and until then the trimming must
// leave the refusal to them and to GitLab.
func TestTrimGraphQLDocument_ADocumentCutShort_EndsTheReading(t *testing.T) {
	document := `query Q($a: [Int] = [1] @d(b: 1), $n: [Int!], $f: Boolean = false) @d(c: 2) {
  x: items(a: $a, n: $n, b: [{c: $n}], d: "e") @include(if: $f) { ... on F @include(if: $f) { id } ...G }
}`
	for end := range len(document) {
		TrimGraphQLDocument(document[:end], nil)
		TrimGraphQLDocument(document[end:], nil, "f")
		TrimGraphQLDocument(document[end:]+document[:end], nil)
	}
	if got := TrimGraphQLDocument("query { }", nil); got != "query { }" {
		t.Errorf("TrimGraphQLDocument() = %q, want a selection set written empty left for GitLab to refuse", got)
	}
}
