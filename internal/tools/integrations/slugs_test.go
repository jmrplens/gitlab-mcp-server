// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestActionSpecs_Slug_PublishesTheIntegrationsOfItsScope verifies the two
// slug sets: a project's holds the integrations a group cannot have and not
// workday, a group's the reverse, and neither offers the short name the
// delete still takes for the GitLab for Slack app, which is not GitLab's.
func TestActionSpecs_Slug_PublishesTheIntegrationsOfItsScope(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"integration_get.slug":          projectIntegrationSlugs,
		"integration_delete.slug":       projectIntegrationSlugs,
		"integration_get_group.slug":    groupIntegrationSlugs,
		"integration_delete_group.slug": groupIntegrationSlugs,
	})
	cases := map[string]struct {
		slug           string
		project, group bool
	}{
		"both":                   {slug: "slack", project: true, group: true},
		"project alone":          {slug: "jenkins", project: true},
		"group alone":            {slug: "workday", group: true},
		"the Slack app":          {slug: "gitlab-slack-application", project: true, group: true},
		"its retired short name": {slug: "slack-application"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			project, group := slices.Contains(projectIntegrationSlugs, tc.slug), slices.Contains(groupIntegrationSlugs, tc.slug)
			if project != tc.project || group != tc.group {
				t.Errorf("%s offered to a project %t and to a group %t, want %t and %t", tc.slug, project, group, tc.project, tc.group)
			}
		})
	}
}

// TestGetAndDelete_EveryPublishedSlug_ReachesItsEndpoint verifies that each
// slug the schema offers a project is served, with a typed client-go method
// or without one, and that the request names the slug.
func TestGetAndDelete_EveryPublishedSlug_ReachesItsEndpoint(t *testing.T) {
	for _, slug := range projectIntegrationSlugs {
		t.Run(slug, func(t *testing.T) {
			got := captureIntegrationPath(t, http.MethodGet, func(c *gitlabclient.Client) error {
				_, err := Get(t.Context(), c, GetInput{ProjectID: "1", Slug: slug})
				return err
			})
			if !strings.HasSuffix(got, "/"+slug) {
				t.Errorf("get reached %q, want a path ending in /%s", got, slug)
			}
			got = captureIntegrationPath(t, http.MethodDelete, func(c *gitlabclient.Client) error {
				return Delete(t.Context(), c, DeleteInput{ProjectID: "1", Slug: slug})
			})
			if !strings.HasSuffix(got, "/"+slug) {
				t.Errorf("delete reached %q, want a path ending in /%s", got, slug)
			}
		})
	}
}

// TestGet_SlugWithoutATypedService_PublishesTheAnswer verifies the integration
// a slug client-go has no method for answers with is published whole, the
// filter rules read from the captured response included, and that a refusal
// keeps the hint of the action.
func TestGet_SlugWithoutATypedService_PublishesTheAnswer(t *testing.T) {
	status, body := http.StatusOK, `{"id":7,"slug":"asana","active":true,"filter":{"push":{"branches":["main"]}}}`
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, status, body)
	}))
	out, err := Get(t.Context(), client, GetInput{ProjectID: "1", Slug: "asana"})
	if err != nil {
		t.Fatalf("Get() error = %v", err)
	}
	if out.Integration.ID != 7 || !out.Integration.Active || out.Integration.Filter["push"] == nil {
		t.Errorf("Get() = %+v, want id 7, active, with the push filter", out.Integration)
	}
	status, body = http.StatusNotFound, `{"message":"404 Not Found"}`
	if _, err = Get(t.Context(), client, GetInput{ProjectID: "1", Slug: "asana"}); err == nil || !strings.Contains(err.Error(), "project.integration_list") {
		t.Errorf("Get() error = %v, want the hint that names project.integration_list", err)
	}
}

// TestIntegrationAt_PathNewRequestRefuses_IsAnError verifies the error of
// client-go's NewRequest is returned before anything is sent.
func TestIntegrationAt_PathNewRequestRefuses_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	const badPath = "projects/%zz/integrations/asana"
	if _, err := getIntegrationAt(t.Context(), client, badPath); err == nil {
		t.Error("getIntegrationAt() error = nil, want the malformed path refused")
	}
	if err := deleteIntegrationAt(t.Context(), client, badPath); err == nil {
		t.Error("deleteIntegrationAt() error = nil, want the malformed path refused")
	}
}
