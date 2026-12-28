// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// definitions_test.go drives the list of audit event types against a fake
// GitLab: the page it asks for, every field it publishes and every answer
// that is not a page.

package auditevents

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// definitionNode is an audit event type as GitLab answers it.
const definitionNode = `{"name":"project_created","description":"A project is | created","featureCategory":"groups_and_projects","milestone":"15.4",` +
	`"savedToDatabase":true,"streamed":true,"introducedByIssue":"https://gitlab.example/issue","introducedByMr":null}`

// definitionPage is a page of the types with a next one.
func definitionPage(nodes string) string {
	return `{"auditEventDefinitions":{"nodes":[` + nodes + `],"pageInfo":{"hasNextPage":true,"hasPreviousPage":false,"endCursor":"next","startCursor":"first"}}}`
}

// definitionClient is a GitLab that answers the list with body.
func definitionClient(t *testing.T, status int, body string, vars *map[string]any) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, testutil.GraphQLHandler(map[string]http.HandlerFunc{
		"auditEventDefinitions": func(w http.ResponseWriter, r *http.Request) {
			sent, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("variables: %v", err)
			}
			if vars != nil {
				*vars = sent
			}
			testutil.RespondJSON(w, status, body)
		},
	}))
}

// TestDefinitionList_PublishesEveryFieldOfAPage reads a page with one type
// GitLab hid, which the answer counts.
func TestDefinitionList_PublishesEveryFieldOfAPage(t *testing.T) {
	var vars map[string]any
	input := DefinitionListInput{First: new(2), After: "cur"}
	out, err := DefinitionList(t.Context(), definitionClient(t, http.StatusOK, data(definitionPage(definitionNode+",null")), &vars), input)
	if err != nil {
		t.Fatalf("DefinitionList() error = %v", err)
	}
	want := []Definition{{
		Name: "project_created", Description: "A project is | created", FeatureCategory: "groups_and_projects", Milestone: "15.4",
		SavedToDatabase: true, Streamed: true, IntroducedByIssue: "https://gitlab.example/issue",
	}}
	if !reflect.DeepEqual(out.Definitions, want) {
		t.Errorf("definitions = %+v, want %+v", out.Definitions, want)
	}
	if want := (toolutil.GraphQLPaginationOutput{HasNextPage: true, EndCursor: "next", StartCursor: "first"}); out.Pagination != want {
		t.Errorf("pagination = %+v, want %+v", out.Pagination, want)
	}
	if want := map[string]any{"first": float64(2), "after": "cur"}; !reflect.DeepEqual(vars, want) {
		t.Errorf("sent %v, want %v", vars, want)
	}
	card := FormatDefinitionListMarkdown(out)
	for _, want := range []string{
		"Audit Event Types (1)",
		"| project_created | A project is &#124; created | groups_and_projects | ✅ | ✅ | 15.4 |",
		"answered 1 of the page's items null", actionStreamEventAllowAddGroup,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(card, want) {
				t.Errorf("the card lacks %q:\n%s", want, card)
			}
		})
	}
	if got := FormatDefinitionListMarkdown(DefinitionListOutput{}); got != toolutil.EmptyMessage("audit event types") {
		t.Errorf("an empty list = %q", got)
	}
}

// TestDefinitionList_WhatIsNotAPage_IsAnError answers the list with each
// thing GitLab says instead of a page.
func TestDefinitionList_WhatIsNotAPage_IsAnError(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{name: "a refusal", status: http.StatusOK, body: refused("insufficient scope"), want: "insufficient scope"},
		{name: "nothing", status: http.StatusOK, body: data(`{"auditEventDefinitions":null}`), want: "answered no page of audit event types and no error"},
		{name: "a page whose list is null", status: http.StatusOK, body: data(`{"auditEventDefinitions":{"nodes":null,"pageInfo":{"hasNextPage":false}}}`), want: "answered no page of audit event types and no error"},
		{name: "only null types", status: http.StatusOK, body: data(definitionPage("null")), want: "answered 1 of the page's items null"},
		{name: "an HTTP error", status: http.StatusBadRequest, body: `{"message":"broken"}`, want: opDefinitionList},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := DefinitionList(t.Context(), definitionClient(t, tt.status, tt.body, nil), DefinitionListInput{})
			assertMentions(t, err, tt.want)
			if !reflect.DeepEqual(out, DefinitionListOutput{}) {
				t.Errorf("published %+v beside the error", out)
			}
		})
	}
	t.Run("both ends of the page", func(t *testing.T) {
		input := DefinitionListInput{First: new(1), Last: new(1)}
		_, err := DefinitionList(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), input)
		assertMentions(t, err, "last")
	})
}

// TestDefinitionList_CarriesTheCallersContext ends the context when the
// request arrives.
func TestDefinitionList_CarriesTheCallersContext(t *testing.T) {
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, data(definitionPage(definitionNode)))
	})
	if _, err := DefinitionList(ctx, client, DefinitionListInput{}); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want the cancellation", err)
	}
}

// TestDefinitionListDocument_Complexity_IsUnderGitLabsLimit records what the
// largest page costs by GitLab's own estimate.
func TestDefinitionListDocument_Complexity_IsUnderGitLabsLimit(t *testing.T) {
	const recorded = 15
	got, err := testutil.GitLabQueryComplexity(queryDefinitionList, map[string]any{"first": 100})
	if err != nil {
		t.Fatalf("GitLabQueryComplexity() error = %v", err)
	}
	if got != recorded || got > testutil.GitLabAuthenticatedMaxComplexity {
		t.Errorf("costs %d, want the recorded %d, under GitLab's %d", got, recorded, testutil.GitLabAuthenticatedMaxComplexity)
	}
}
