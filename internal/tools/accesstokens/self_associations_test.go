// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// self_associations_test.go covers the read of the groups and projects the
// calling personal access token reaches, GET
// /personal_access_tokens/self/associations: the query it sends, every field
// of the entity it publishes, the pagination GitLab's headers carry, the
// refusals and their hints, the context the request carries, and the tables
// it renders.
package accesstokens

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// selfAssociationsJSON is the API::Entities::PersonalAccessTokenAssociations
// the route answers: a top-level group and a subgroup, and a project the user
// reaches through its group alone.
const selfAssociationsJSON = `{"groups":[` +
	`{"id":1,"web_url":"https://gitlab.example.com/groups/test","name":"Test","parent_id":null,"organization_id":1,"access_levels":20,"visibility":"public"},` +
	`{"id":3,"web_url":"https://gitlab.example.com/groups/test/private","name":"Private","parent_id":1,"organization_id":1,"access_levels":50,"visibility":"private"}],` +
	`"projects":[{"id":1337,"description":null,"name":"Test Project","name_with_namespace":"Test / Test Project","path":"test-project",` +
	`"path_with_namespace":"test/test-project","created_at":"2024-07-02T13:37:00.123Z","access_levels":{"project_access_level":null,"group_access_level":20},` +
	`"visibility":"private","web_url":"https://gitlab.example.com/test/test-project",` +
	`"namespace":{"id":1,"name":"Test","path":"test","kind":"group","full_path":"test","parent_id":null,"avatar_url":null,"web_url":"https://gitlab.example.com/groups/test"}}]}`

// TestPersonalSelfAssociations_SendsTheQueryAndPublishesTheEntity holds the
// read to its route, to the min_access_level and pagination it sends, to every
// field of both lists, and to the pagination of the headers.
func TestPersonalSelfAssociations_SendsTheQueryAndPublishesTheEntity(t *testing.T) {
	var gotPath, gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotQuery = r.URL.Path, r.URL.Query().Encode()
		testutil.RespondJSONWithPagination(w, http.StatusOK, selfAssociationsJSON,
			testutil.PaginationHeaders{Page: "2", PerPage: "5", NextPage: "3", PrevPage: "1"})
	}))

	out, err := PersonalSelfAssociations(t.Context(), client, PersonalSelfAssociationsInput{
		MinAccessLevel: 20, Page: 2, PerPage: 5,
	})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if gotPath != "/api/v4/personal_access_tokens/self/associations" {
		t.Errorf("path = %q", gotPath)
	}
	if want := "min_access_level=20&page=2&per_page=5"; gotQuery != want {
		t.Errorf("query = %q, want %q", gotQuery, want)
	}
	one, twenty, fifty := int64(1), 20, 50
	wantGroups := []AssociatedGroupOutput{
		{ID: 1, Name: "Test", WebURL: "https://gitlab.example.com/groups/test", OrganizationID: &one, AccessLevels: &twenty, Visibility: "public"},
		{ID: 3, Name: "Private", WebURL: "https://gitlab.example.com/groups/test/private", ParentID: &one, OrganizationID: &one, AccessLevels: &fifty, Visibility: "private"},
	}
	if !reflect.DeepEqual(out.Groups, wantGroups) {
		t.Errorf("groups = %+v, want %+v", out.Groups, wantGroups)
	}
	wantProjects := []AssociatedProjectOutput{{
		ID: 1337, Name: "Test Project", NameWithNamespace: "Test / Test Project", Path: "test-project",
		PathWithNamespace: "test/test-project", CreatedAt: "2024-07-02T13:37:00Z",
		AccessLevels: AssociatedProjectAccessOutput{GroupAccessLevel: &twenty}, Visibility: "private",
		WebURL:    "https://gitlab.example.com/test/test-project",
		Namespace: &AssociatedNamespaceOutput{ID: 1, Name: "Test", Path: "test", Kind: "group", FullPath: "test", WebURL: "https://gitlab.example.com/groups/test"},
	}}
	if !reflect.DeepEqual(out.Projects, wantProjects) {
		t.Errorf("projects = %+v, want %+v", out.Projects, wantProjects)
	}
	if out.Pagination.Page != 2 || out.Pagination.NextPage != 3 || !out.Pagination.HasMore {
		t.Errorf("pagination = %+v, want page 2 with page 3 after it", out.Pagination)
	}
}

// TestPersonalSelfAssociations_PagesBothLists holds the pagination to both
// lists, though GitLab's headers describe the projects alone: a full page of
// groups beside a short page of projects names the next page, a short page of
// both names none, a full page of projects keeps the next page GitLab named,
// and the project totals GitLab sends are never published as the size of
// both lists, in the output or in the heading.
func TestPersonalSelfAssociations_PagesBothLists(t *testing.T) {
	groupsJSON := func(n int) string {
		rows := make([]string, n)
		for i := range rows {
			rows[i] = `{"id":` + strconv.Itoa(i+1) + `,"name":"g","web_url":"https://gitlab.example.com/groups/g"}`
		}
		return `[` + strings.Join(rows, ",") + `]`
	}
	const oneProject = `[{"id":7,"name":"p","path":"p","path_with_namespace":"u/p","access_levels":{},"web_url":"https://gitlab.example.com/u/p"}]`
	tests := []struct {
		name        string
		groups      int
		input       PersonalSelfAssociationsInput
		headers     testutil.PaginationHeaders
		wantNext    int64
		wantMore    bool
		wantHeading string
	}{
		{
			name: "full groups page, short projects page", groups: 3, input: PersonalSelfAssociationsInput{PaginationInput: toolutil.PaginationInput{PerPage: 3}},
			headers:  testutil.PaginationHeaders{Page: "1", PerPage: "3", Total: "1", TotalPages: "1"},
			wantNext: 2, wantMore: true, wantHeading: "## Token Associations (4 shown, more available)",
		},
		{
			name: "full groups page on a later page, no per_page header", groups: 20, input: PersonalSelfAssociationsInput{PaginationInput: toolutil.PaginationInput{Page: 2}},
			headers:  testutil.PaginationHeaders{Page: "2", PrevPage: "1"},
			wantNext: 3, wantMore: true, wantHeading: "## Token Associations (21 shown, more available)",
		},
		{
			name: "full groups page, per_page taken from the request", groups: 5, input: PersonalSelfAssociationsInput{PaginationInput: toolutil.PaginationInput{PerPage: 5}},
			wantNext: 2, wantMore: true, wantHeading: "## Token Associations (6 shown, more available)",
		},
		{
			name: "short pages of both", groups: 2, input: PersonalSelfAssociationsInput{PaginationInput: toolutil.PaginationInput{PerPage: 3}},
			headers:  testutil.PaginationHeaders{Page: "1", PerPage: "3", Total: "1", TotalPages: "1"},
			wantNext: 0, wantMore: false, wantHeading: "## Token Associations (3)",
		},
		{
			name: "projects page names the next page", groups: 1, input: PersonalSelfAssociationsInput{PaginationInput: toolutil.PaginationInput{PerPage: 3}},
			headers:  testutil.PaginationHeaders{Page: "1", PerPage: "3", NextPage: "2", Total: "9", TotalPages: "3"},
			wantNext: 2, wantMore: true, wantHeading: "## Token Associations (2 shown, more available)",
		},
		{
			name: "full pages of both, the next one as GitLab names it", groups: 3, input: PersonalSelfAssociationsInput{PaginationInput: toolutil.PaginationInput{PerPage: 3}},
			headers:  testutil.PaginationHeaders{Page: "1", PerPage: "3", NextPage: "4", Total: "9", TotalPages: "5"},
			wantNext: 4, wantMore: true, wantHeading: "## Token Associations (4 shown, more available)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"groups":` + groupsJSON(tt.groups) + `,"projects":` + oneProject + `}`
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSONWithPagination(w, http.StatusOK, body, tt.headers)
			}))
			out, err := PersonalSelfAssociations(t.Context(), client, tt.input)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if out.Pagination.NextPage != tt.wantNext || out.Pagination.HasMore != tt.wantMore {
				t.Errorf("pagination = %+v, want next page %d and has_more %v", out.Pagination, tt.wantNext, tt.wantMore)
			}
			if out.Pagination.TotalItems != 0 || out.Pagination.TotalPages != 0 {
				t.Errorf("pagination = %+v publishes the projects' totals as the size of both lists", out.Pagination)
			}
			if heading := FormatSelfAssociationsMarkdown(out); !strings.HasPrefix(heading, tt.wantHeading+"\n") {
				t.Errorf("markdown opens with %q, want %q", strings.SplitN(heading, "\n", 2)[0], tt.wantHeading)
			}
		})
	}
}

// TestPersonalSelfAssociations_SendsNoFilterLeftOut verifies a call naming no
// filter sends no query at all, and that a project with a description and an
// avatar on its namespace publishes both.
func TestPersonalSelfAssociations_SendsNoFilterLeftOut(t *testing.T) {
	var gotQuery string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		testutil.RespondJSON(w, http.StatusOK, `{"groups":[],"projects":[{"id":2,"description":"Leet","name":"p","path":"p",`+
			`"path_with_namespace":"u/p","access_levels":{"project_access_level":40,"group_access_level":null},"web_url":"https://gitlab.example.com/u/p",`+
			`"namespace":{"id":9,"name":"u","path":"u","kind":"user","full_path":"u","avatar_url":"https://gitlab.example.com/a.png"}}]}`)
	}))
	out, err := PersonalSelfAssociations(t.Context(), client, PersonalSelfAssociationsInput{})
	if err != nil {
		t.Fatalf(fmtUnexpErr, err)
	}
	if gotQuery != "" {
		t.Errorf("query = %q, want none", gotQuery)
	}
	if len(out.Groups) != 0 || len(out.Projects) != 1 {
		t.Fatalf("output = %+v, want no group and one project", out)
	}
	project := out.Projects[0]
	if project.Description != "Leet" || project.Namespace == nil || project.Namespace.AvatarURL != "https://gitlab.example.com/a.png" || project.CreatedAt != "" {
		t.Errorf("project = %+v, want the description, the namespace avatar and no creation time", project)
	}
	if project.AccessLevels.ProjectAccessLevel == nil || *project.AccessLevels.ProjectAccessLevel != 40 || project.AccessLevels.GroupAccessLevel != nil {
		t.Errorf("access levels = %+v, want project 40 and no group level", project.AccessLevels)
	}
}

// TestPersonalSelfAssociations_Errors covers a 400, which names what the route
// answers it for, any other refusal under the read's own name, a request that
// could not be built, and a context already ended, which sends nothing and
// answers the context's error alone.
func TestPersonalSelfAssociations_Errors(t *testing.T) {
	tests := []struct {
		name     string
		status   int
		wantText string
	}{
		{name: "bad request", status: http.StatusBadRequest, wantText: "only a personal access token"},
		{name: "unauthorized", status: http.StatusUnauthorized, wantText: "personal_access_token_self_associations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			_, err := PersonalSelfAssociations(t.Context(), client, PersonalSelfAssociationsInput{})
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
		})
	}
	t.Run("request not built", func(t *testing.T) {
		client, refused := testutil.NewRefusingClient(t)
		_, err := PersonalSelfAssociations(t.Context(), client, PersonalSelfAssociationsInput{})
		refused.AssertOnly(t, err, http.MethodGet, "/api/v4/personal_access_tokens/self/associations")
		if err == nil || !strings.HasPrefix(err.Error(), "personal_access_token_self_associations:") {
			t.Errorf("error = %v, want one under the read's own name", err)
		}
	})
	t.Run("already cancelled", func(t *testing.T) {
		client := testutil.NewTestClient(t, http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
			t.Error("a request was sent on a cancelled context")
		}))
		if _, err := PersonalSelfAssociations(testutil.CancelledCtx(t), client, PersonalSelfAssociationsInput{}); err == nil || err.Error() != context.Canceled.Error() {
			t.Fatalf("error = %v, want %v and nothing around it", err, context.Canceled)
		}
	})
}

// TestPersonalSelfAssociations_CarriesTheCallersContext holds the request to
// the handler's context: a context that ends when the request arrives ends the
// call.
func TestPersonalSelfAssociations_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, selfAssociationsJSON)
	})
	if _, err := PersonalSelfAssociations(ctx, client, PersonalSelfAssociationsInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
	}
}

// TestFormatSelfAssociationsMarkdown_OneListEmpty_RendersTheOther verifies a
// token that reaches only groups, or only projects, renders that table and no
// heading for the other.
func TestFormatSelfAssociationsMarkdown_OneListEmpty_RendersTheOther(t *testing.T) {
	const groups, projects = "### Groups (1)", "### Projects (1)"
	tests := []struct {
		name, want, notWant string
		out                 PersonalSelfAssociationsOutput
	}{
		{name: "groups alone", want: groups, notWant: "### Projects", out: PersonalSelfAssociationsOutput{Groups: []AssociatedGroupOutput{{ID: 1, Name: "g"}}}},
		{name: "projects alone", want: projects, notWant: "### Groups", out: PersonalSelfAssociationsOutput{Projects: []AssociatedProjectOutput{{ID: 2, PathWithNamespace: "u/p"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FormatSelfAssociationsMarkdown(tt.out); !strings.Contains(got, tt.want) || strings.Contains(got, tt.notWant) {
				t.Errorf("result = %s\nwant %q and no %q", got, tt.want, tt.notWant)
			}
		})
	}
}

// TestFormatSelfAssociationsMarkdown verifies both tables: each group and
// project linked to GitLab with its name escaped, each level named or a dash
// where GitLab sent none, the hint to keep the links, and the sentence an
// empty answer renders.
func TestFormatSelfAssociationsMarkdown(t *testing.T) {
	twenty := 20
	got := FormatSelfAssociationsMarkdown(PersonalSelfAssociationsOutput{
		Groups:   []AssociatedGroupOutput{{ID: 1, Name: "Te|st", WebURL: "https://gitlab.example.com/groups/test", AccessLevels: &twenty, Visibility: "public"}},
		Projects: []AssociatedProjectOutput{{ID: 1337, PathWithNamespace: "test/proj", WebURL: "https://gitlab.example.com/test/proj", AccessLevels: AssociatedProjectAccessOutput{GroupAccessLevel: &twenty}}},
	})
	for _, want := range []string{
		"## Token Associations (2)",
		"### Groups (1)",
		"https://gitlab.example.com/groups/test",
		"Reporter (20)",
		"### Projects (1)",
		"[test/proj](https://gitlab.example.com/test/proj)",
		"| - |",
		toolutil.HintPreserveLinks,
		"project.get",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("result lacks %q:\n%s", want, got)
			}
		})
	}
	if strings.Contains(got, "Te|st") {
		t.Errorf("a group name's pipe reached the table unescaped:\n%s", got)
	}
	if empty := FormatSelfAssociationsMarkdown(PersonalSelfAssociationsOutput{}); !strings.HasPrefix(empty, "No groups or projects") {
		t.Errorf("empty result = %q", empty)
	}
}
