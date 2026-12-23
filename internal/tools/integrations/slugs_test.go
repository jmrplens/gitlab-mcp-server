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

// TestActionSpecs_Slug_PublishesTheIntegrationsOfItsScope verifies the four
// slug sets: a project's hold the integrations a group cannot have and
// neither workday nor zentao, a group's the reverse, no delete offers the
// integration the API cannot disable, and the project delete alone still
// offers the name it took for the GitLab for Slack app before GitLab's.
func TestActionSpecs_Slug_PublishesTheIntegrationsOfItsScope(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"integration_get.slug":          projectIntegrationSlugs,
		"integration_delete.slug":       projectIntegrationDeleteSlugs,
		"integration_get_group.slug":    groupIntegrationSlugs,
		"integration_delete_group.slug": groupIntegrationDeleteSlugs,
	})
	type offer struct{ projectGet, projectDelete, groupGet, groupDelete bool }
	cases := map[string]struct {
		slug string
		want offer
	}{
		"both":                 {slug: "slack", want: offer{true, true, true, true}},
		"project alone":        {slug: "jenkins", want: offer{projectGet: true, projectDelete: true}},
		"group alone":          {slug: "workday", want: offer{groupGet: true, groupDelete: true}},
		"disabled on projects": {slug: "zentao", want: offer{groupGet: true, groupDelete: true}},
		"read alone":           {slug: slugJiraCloudApp, want: offer{projectGet: true, groupGet: true}},
		"the Slack app":        {slug: "gitlab-slack-application", want: offer{true, true, true, true}},
		"its earlier name":     {slug: slugSlackApplication, want: offer{projectDelete: true}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := offer{
				projectGet:    slices.Contains(projectIntegrationSlugs, tc.slug),
				projectDelete: slices.Contains(projectIntegrationDeleteSlugs, tc.slug),
				groupGet:      slices.Contains(groupIntegrationSlugs, tc.slug),
				groupDelete:   slices.Contains(groupIntegrationDeleteSlugs, tc.slug),
			}
			if got != tc.want {
				t.Errorf("%s offered to %+v, want %+v", tc.slug, got, tc.want)
			}
		})
	}
}

// TestGet_EveryPublishedSlug_ReachesItsEndpoint verifies that each slug the
// schema offers the read of a project is served, with a typed client-go
// method or without one, and that the request names the slug.
func TestGet_EveryPublishedSlug_ReachesItsEndpoint(t *testing.T) {
	for _, slug := range projectIntegrationSlugs {
		t.Run(slug, func(t *testing.T) {
			got := captureIntegrationPath(t, http.MethodGet, func(c *gitlabclient.Client) error {
				_, err := Get(t.Context(), c, GetInput{ProjectID: "1", Slug: slug})
				return err
			})
			if !strings.HasSuffix(got, "/"+slug) {
				t.Errorf("get reached %q, want a path ending in /%s", got, slug)
			}
		})
	}
}

// TestDelete_EveryPublishedSlug_ReachesItsEndpoint is the same for the
// delete, whose earlier name of the GitLab for Slack app is sent as GitLab's.
func TestDelete_EveryPublishedSlug_ReachesItsEndpoint(t *testing.T) {
	for _, slug := range projectIntegrationDeleteSlugs {
		t.Run(slug, func(t *testing.T) {
			want := slug
			if slug == slugSlackApplication {
				want = "gitlab-slack-application"
			}
			got := captureIntegrationPath(t, http.MethodDelete, func(c *gitlabclient.Client) error {
				return Delete(t.Context(), c, DeleteInput{ProjectID: "1", Slug: slug})
			})
			if !strings.HasSuffix(got, "/"+want) {
				t.Errorf("delete reached %q, want a path ending in /%s", got, want)
			}
		})
	}
}

// TestProjectSlug_GitLabCannotServe_IsRefusedBeforeAnyRequest verifies the
// two integrations a project's routes always refuse: zentao, disabled on
// every project, and the delete of the GitLab for Jira Cloud app.
func TestProjectSlug_GitLabCannotServe_IsRefusedBeforeAnyRequest(t *testing.T) {
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	_, getErr := Get(t.Context(), client, GetInput{ProjectID: "1", Slug: "zentao"})
	cases := map[string]error{
		"get zentao":            getErr,
		"delete zentao":         Delete(t.Context(), client, DeleteInput{ProjectID: "1", Slug: "zentao"}),
		"delete jira-cloud-app": Delete(t.Context(), client, DeleteInput{ProjectID: "1", Slug: slugJiraCloudApp}),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), "unsupported integration slug") {
				t.Errorf("error = %v, want the slug refused as unsupported", err)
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
