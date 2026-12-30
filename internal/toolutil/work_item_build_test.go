// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// work_item_build_test.go covers the document edits of work_item_build.go
// that the work item actions do not reach. What each action sends on each
// build is held in internal/tools/workitems.
package toolutil

import (
	"net/http"
	"testing"

	"github.com/hashicorp/go-retryablehttp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestWithoutSelection_TakesOutTheWholeField covers a widget that names what
// it holds after itself, one the document does not select, a leaf of the same
// name, and a document that ends early.
func TestWithoutSelection_TakesOutTheWholeField(t *testing.T) {
	cases := map[string]struct {
		query, want string
		wantErr     bool
	}{
		"the widget and what it holds share a name": {
			query: "features { status { status { name } } weight { weight } }", want: "features { weight { weight } }",
		},
		"not selected":     {query: "workItem { id }", want: "workItem { id }"},
		"a leaf is no one": {query: "labels { status color }", want: "labels { status color }"},
		"another field ending the same": {
			query: "features { verificationstatus { x } }", want: "features { verificationstatus { x } }",
		},
		"never closed": {query: "features { status { status { name }", wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := withoutSelection(tc.query, "status")
			if (err != nil) != tc.wantErr {
				t.Fatalf("withoutSelection() error = %v, want one: %t", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("withoutSelection() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestWorkItemDocumentForBuild_OnCommunityEdition_EditsTheDocumentOrRefusesIt
// checks a document loses every field only Enterprise Edition has, and that
// one that ends early is refused before it is sent, rather than sent with half
// a selection in it. A client that has not read the build edits nothing.
func TestWorkItemDocumentForBuild_OnCommunityEdition_EditsTheDocumentOrRefusesIt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"version":"19.7.0","revision":"abc","enterprise":false}`)
	}))
	if WorkItemDocumentForBuild(client) != nil {
		t.Error("a build nobody read has its documents changed")
	}
	if _, err := client.Initialize(t.Context()); err != nil {
		t.Fatalf("initialize the client: %v", err)
	}
	cases := map[string]struct {
		body, want string
		wantErr    bool
	}{
		"complete": {
			body: `{"query":"{ features { color { color } weight { weight } labels { id } } }","variables":{}}`,
			want: `{"query":"{ features { labels { id } } }","variables":{}}`,
		},
		"ending inside a selection": {body: `{"query":"{ features { color {","variables":{}}`, wantErr: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req, err := retryablehttp.NewRequestWithContext(t.Context(), http.MethodPost, "https://gitlab.example.com/api/graphql", []byte(tc.body))
			if err != nil {
				t.Fatalf("build the request: %v", err)
			}
			if err = WorkItemDocumentForBuild(client)(req); (err != nil) != tc.wantErr {
				t.Fatalf("the document edit error = %v, want one: %t", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			sent, err := req.BodyBytes()
			if err != nil {
				t.Fatalf("read the request: %v", err)
			}
			if string(sent) != tc.want {
				t.Errorf("the request holds %s, want %s", sent, tc.want)
			}
		})
	}
}
