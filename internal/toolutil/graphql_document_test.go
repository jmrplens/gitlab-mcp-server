// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import "testing"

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
// spend them and the optional selections it asked for, and nothing else. A
// GitLab older than an argument or a field refuses the whole document that
// names it, so a name left behind by an unset input would stop the call on
// every such instance.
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
) {
  project(fullPath: $path) {
    items {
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
) {
  project(fullPath: $path) {
    items(
      severity: $severity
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
