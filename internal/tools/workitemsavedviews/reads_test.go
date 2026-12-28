// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// reads_test.go holds the two reads to the fields and filters client-go's do
// not have: what a view says of its author, its changes and its address, what
// each filter sends, and what is refused before a request.
package workitemsavedviews

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// fullViewFields are the fields both reads publish beyond client-go's.
const fullViewFields = `"shareUrl": "https://gitlab.example.com/groups/my-group/-/work_items/views/7",
	"updatedAt": "2026-12-01T10:00:00Z",
	"author": {"id": "gid://gitlab/User/5", "username": "alice", "name": "Alice", "webUrl": "https://gitlab.example.com/alice"}`

// answerViews answers either read with nodes and keeps the variables sent.
func answerViews(t *testing.T, nodes string, sent *[]map[string]any) http.Handler {
	t.Helper()
	return testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"savedViews(": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("ParseGraphQLVariables error: %v", err)
			}
			*sent = append(*sent, vars)
			testutil.RespondGraphQL(w, http.StatusOK, `{"namespace": {"savedViews": {"nodes": [`+nodes+`], "pageInfo": {"hasNextPage": false, "hasPreviousPage": false}}}}`)
		},
	})
}

// wantAuthor is the author of [fullViewFields].
var wantAuthor = &Author{ID: 5, Username: "alice", Name: "Alice", WebURL: "https://gitlab.example.com/alice"}

// TestGet_PublishesAuthorAddressAndWarnings verifies that one view carries who
// wrote it, when it last changed, the address it is shared by and what GitLab
// warns of in its filters.
func TestGet_PublishesAuthorAddressAndWarnings(t *testing.T) {
	var sent []map[string]any
	client := testutil.NewTestClient(t, answerViews(t, `{"id": "gid://gitlab/WorkItems::SavedViews::SavedView/7", "name": "Mine", "isPrivate": true, "subscribed": true,
		"filters": {"labelName": ["gone"]}, "filterWarnings": [{"field": "labelName", "message": "label not found"}], `+fullViewFields+`}`, &sent))
	out, err := Get(t.Context(), client, GetInput{NamespacePath: "my-group", SavedViewID: 7})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	want := Item{
		ID: 7, GID: "gid://gitlab/WorkItems::SavedViews::SavedView/7", Name: "Mine", IsPrivate: true, Subscribed: true,
		Filters:        map[string]any{"labelName": []any{"gone"}},
		FilterWarnings: []FilterWarning{{Field: "labelName", Message: "label not found"}},
		ShareURL:       "https://gitlab.example.com/groups/my-group/-/work_items/views/7",
		UpdatedAt:      "2026-12-01T10:00:00Z",
		Author:         wantAuthor,
	}
	if !reflect.DeepEqual(out.SavedView, want) {
		t.Errorf("SavedView = %+v, want %+v", out.SavedView, want)
	}
}

// oneView is a view as the list answers it.
const oneView = `{"id": "gid://gitlab/WorkItems::SavedViews::SavedView/7", "name": "Mine", "isPrivate": false, "subscribed": false, ` + fullViewFields + `}`

// TestList_Filters_SendTheirVariables verifies that each filter reaches GitLab
// and that an unset one is not sent, so a call made before they existed asks
// what it asked then.
func TestList_Filters_SendTheirVariables(t *testing.T) {
	tests := []struct {
		name  string
		input ListInput
		want  map[string]any
	}{
		{"none", ListInput{}, map[string]any{}},
		{"search", ListInput{Search: "triage"}, map[string]any{"search": "triage"}},
		{"sort by name", ListInput{Sort: "NAME_ASC"}, map[string]any{"sort": "NAME_ASC"}},
		{"own order of the followed", ListInput{Sort: "RELATIVE_POSITION", SubscribedOnly: true}, map[string]any{"sort": "RELATIVE_POSITION", "subscribedOnly": true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var sent []map[string]any
			client := testutil.NewTestClient(t, answerViews(t, oneView, &sent))
			input := tt.input
			input.NamespacePath = "my-group"
			out, err := List(t.Context(), client, input)
			if err != nil {
				t.Fatalf("List() error = %v", err)
			}
			if len(sent) != 1 {
				t.Fatalf("sent %d requests, want 1", len(sent))
			}
			tt.want["fullPath"], tt.want["first"] = "my-group", float64(20)
			if !reflect.DeepEqual(sent[0], tt.want) {
				t.Errorf("variables = %v, want %v", sent[0], tt.want)
			}
			if len(out.SavedViews) != 1 || !reflect.DeepEqual(out.SavedViews[0].Author, wantAuthor) || out.SavedViews[0].UpdatedAt == "" || out.SavedViews[0].ShareURL == "" {
				t.Errorf("SavedViews = %+v, want the one view with its author, update time and address", out.SavedViews)
			}
			if card := FormatListMarkdown(out); strings.Contains(card, "answered this page in part") {
				t.Errorf("card = %q, want no word of a page answered in part", card)
			}
		})
	}
}

// TestList_NullEntries_AreLeftOutAndNamed verifies that a view GitLab could not
// resolve, which it answers with a null where the view sits and usually a
// reason in errors[], costs the page that view alone: the rest is published and
// the card says what is missing. A page with no view left and a connection
// answered null are errors, since either would read as a namespace with no
// views.
func TestList_NullEntries_AreLeftOutAndNamed(t *testing.T) {
	const reason = `"errors":[{"message":"Internal server error","path":["namespace","savedViews","nodes",0]}]`
	nodes := func(list string) string { return `{"nodes":[` + list + `]}` }
	list := func(t *testing.T, savedViews, errs string) (ListOutput, error) {
		t.Helper()
		body := `{"data":{"namespace":{"savedViews":` + savedViews + `}}`
		if errs != "" {
			body += "," + errs
		}
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, body+"}")
		}))
		return List(t.Context(), client, ListInput{NamespacePath: "my-group"})
	}

	kept := []struct{ name, nodes, errs, account string }{
		{"with a reason", nodes("null," + oneView), reason, "Internal server error"},
		{"without a reason", nodes("null," + oneView), "", "answered 1 of the page's items null"},
	}
	for _, tt := range kept {
		t.Run("one null "+tt.name, func(t *testing.T) {
			out, err := list(t, tt.nodes, tt.errs)
			if err != nil {
				t.Fatalf("List() error = %v, want the view GitLab answered", err)
			}
			if len(out.SavedViews) != 1 || out.SavedViews[0].ID != 7 {
				t.Errorf("SavedViews = %+v, want the one GitLab answered", out.SavedViews)
			}
			if card := FormatListMarkdown(out); !strings.Contains(card, "answered this page in part") || !strings.Contains(card, tt.account) {
				t.Errorf("card = %q, want it to name the view left out by %q", card, tt.account)
			}
		})
	}

	refused := []struct{ name, savedViews, errs, want string }{
		{"nulls alone with a reason", nodes("null"), reason, "Internal server error"},
		{"nulls alone without a reason", nodes("null,null"), "", "answered 2 of the page's items null"},
		{"no connection with a reason", "null", reason, "Internal server error"},
		{"no connection without a reason", "null", "", "unknown rather than none"},
		{"no list with a reason", `{"nodes":null}`, reason, "Internal server error"},
		{"no list without a reason", `{"nodes":null}`, "", "unknown rather than none"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			out, err := list(t, tt.savedViews, tt.errs)
			if err == nil || !strings.HasPrefix(err.Error(), operationList) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("List() = %+v, %v, want an error under %s naming %q", out, err, operationList, tt.want)
			}
		})
	}
}

// TestReads_FailedRequest_BlamesNeitherTheViewNorThePath verifies that a
// request GitLab failed over HTTP is reported with its status alone. GitLab
// answers a namespace or a view it does not find with HTTP 200, so a 404 is the
// GraphQL endpoint's own and says nothing about either input.
func TestReads_FailedRequest_BlamesNeitherTheViewNorThePath(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Not Found"}`)
	}))
	tests := []struct {
		name, operation string
		read            func() error
	}{
		{"get", operationGet, func() error {
			_, err := Get(t.Context(), client, GetInput{NamespacePath: "my-group", SavedViewID: 7})
			return err
		}},
		{"list", operationList, func() error {
			_, err := List(t.Context(), client, ListInput{NamespacePath: "my-group"})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.read()
			if err == nil {
				t.Fatal("error = nil, want the 404")
			}
			if !strings.HasPrefix(err.Error(), tt.operation) || !toolutil.IsHTTPStatus(err, http.StatusNotFound) {
				t.Errorf("error = %q, want the 404 under %s", err, tt.operation)
			}
			for _, unwanted := range []string{"saved_view_id", "namespace_path"} {
				if strings.Contains(err.Error(), unwanted) {
					t.Errorf("error = %q, want no %q in it", err, unwanted)
				}
			}
		})
	}
}

// TestList_RelativePositionOfEveryView_IsRefused verifies that the order GitLab
// would replace without saying so is refused before a request.
func TestList_RelativePositionOfEveryView_IsRefused(t *testing.T) {
	client := testutil.NewTestClient(t, refusingHandler(t))
	_, err := List(t.Context(), client, ListInput{NamespacePath: "my-group", Sort: "RELATIVE_POSITION"})
	if err == nil || !strings.Contains(err.Error(), "subscribed_only") {
		t.Errorf("List() error = %v, want it to name subscribed_only", err)
	}
}

// TestListVariables_DocumentWithoutAPage_IsRefused verifies that a document
// declaring no page variables is refused rather than sent a page it drops.
func TestListVariables_DocumentWithoutAPage_IsRefused(t *testing.T) {
	if vars, err := (ListInput{}).listVariables(queryGetSavedView); err == nil {
		t.Errorf("listVariables() = %v, want the document refused", vars)
	}
}

// TestReads_RefusedDocument_ReportGitLabsReason verifies that the top-level
// errors GitLab answers with HTTP 200 reach the caller from both reads, that
// ones beside a view it did answer are named on its card instead, and that a
// view it answers as null is one that was not found.
func TestReads_RefusedDocument_ReportGitLabsReason(t *testing.T) {
	refusing := testutil.NewTestClient(t, testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"savedViews(": func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondGraphQLError(w, http.StatusOK, "saved views are disabled")
		},
	}))
	t.Run("get", func(t *testing.T) {
		_, err := Get(t.Context(), refusing, GetInput{NamespacePath: "my-group", SavedViewID: 7})
		if err == nil || !strings.Contains(err.Error(), "saved views are disabled") {
			t.Errorf("Get() error = %v, want GitLab's reason", err)
		}
	})
	t.Run("list", func(t *testing.T) {
		_, err := List(t.Context(), refusing, ListInput{NamespacePath: "my-group"})
		if err == nil || !strings.Contains(err.Error(), "saved views are disabled") {
			t.Errorf("List() error = %v, want GitLab's reason", err)
		}
	})
	t.Run("a view with a field GitLab could not resolve", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"savedViews":{"nodes":[`+oneView+`]}}},
				"errors":[{"message":"the filters timed out","path":["namespace","savedViews","nodes",0,"filters"]}]}`)
		}))
		out, err := Get(t.Context(), client, GetInput{NamespacePath: "my-group", SavedViewID: 7})
		if err != nil || out.SavedView.ID != 7 {
			t.Fatalf("Get() = %+v, %v, want the view GitLab answered", out, err)
		}
		if card := FormatGetMarkdown(out); !strings.Contains(card, "GitLab answered this saved view in part") || !strings.Contains(card, "the filters timed out") {
			t.Errorf("the card does not say which field is unknown, so the view reads as unfiltered:\n%s", card)
		}
	})
	t.Run("a view GitLab could not resolve", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"savedViews":{"nodes":[null]}}},
				"errors":[{"message":"the view timed out","path":["namespace","savedViews","nodes",0]}]}`)
		}))
		_, err := Get(t.Context(), client, GetInput{NamespacePath: "my-group", SavedViewID: 7})
		if err == nil || !strings.Contains(err.Error(), "the view timed out") {
			t.Errorf("Get() error = %v, want GitLab's reason", err)
		}
	})
	t.Run("a view answered as null", func(t *testing.T) {
		var sent []map[string]any
		client := testutil.NewTestClient(t, answerViews(t, `null`, &sent))
		_, err := Get(t.Context(), client, GetInput{NamespacePath: "my-group", SavedViewID: 7})
		if err == nil || !strings.Contains(err.Error(), "saved_view_id") {
			t.Errorf("Get() error = %v, want the not-found hint", err)
		}
	})
	for name, savedViews := range map[string]string{"no connection": `null`, "no list": `{"nodes":null}`} {
		t.Run(name+" is not a view that does not exist", func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data":{"namespace":{"savedViews":`+savedViews+`}}}`)
			}))
			_, err := Get(t.Context(), client, GetInput{NamespacePath: "my-group", SavedViewID: 7})
			if err == nil || !strings.HasPrefix(err.Error(), operationGet) || !strings.Contains(err.Error(), "unknown rather than none") || strings.Contains(err.Error(), "saved_view_id") {
				t.Errorf("Get() error = %v, want one saying the view is unknown", err)
			}
		})
	}
}
