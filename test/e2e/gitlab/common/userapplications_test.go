// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// userapplications_test.go covers the OAuth applications the run user owns,
// from create to delete: the create answers the client secret, the read and
// the listing find the application, the update renames it and replaces its
// scopes, and after the delete the read is refused. client-go reaches only
// the instance's applications, so the cleanup deletes through the instance
// route, which an administrator may send for any application.

package common

import (
	"context"
	"net/http"
	"slices"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// granularOAuthTokensFlag is the feature flag GitLab keeps fine-grained
// permissions of OAuth applications behind.
const granularOAuthTokensFlag = "granular_oauth_tokens"

// TestUserApplications_CreateReadUpdateDelete runs an application's whole
// life on every surface.
func TestUserApplications_CreateReadUpdateDelete(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("oauth-app")

		created := harness.Do[users.UserApplicationOutput](s, actionUserApplicationCreate, map[string]any{
			"name": name, "redirect_uri": "https://example.com/callback", "scopes": "read_user", "confidential": true,
		})
		if created.ID == 0 || created.Secret == "" || created.ApplicationID == "" {
			e.T.Fatalf("application_create answered %+v, want an application with its client ID and secret", created)
		}
		e.Defer("oauth application", func(ctx context.Context) error {
			_, err := e.Client().GL().Applications.DeleteApplication(created.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})
		byID := map[string]any{"id": created.ID}

		got := harness.Do[users.UserApplicationOutput](s, actionUserApplicationGet, byID)
		if got.ApplicationName != name || got.Secret != "" {
			e.T.Errorf("application_get answered %+v, want %q with no secret", got, name)
		}
		listed := harness.Do[users.UserApplicationListOutput](s, actionUserApplicationList, map[string]any{"per_page": 100})
		if !slices.ContainsFunc(listed.Applications, func(a users.UserApplicationOutput) bool { return a.ID == created.ID }) {
			e.T.Errorf("the run user's applications do not hold application %d", created.ID)
		}

		renamed := name + "-renamed"
		updated := harness.Do[users.UserApplicationOutput](s, actionUserApplicationUpdate, withParams(byID, map[string]any{"name": renamed, "scopes": "read_user openid"}))
		if updated.ApplicationName != renamed || !slices.Contains(updated.Scopes, "openid") {
			e.T.Errorf("application_update answered %+v, want %q with the openid scope", updated, renamed)
		}

		harness.DoVoid(s, actionUserApplicationDelete, byID)
		harness.ExpectToolError(s, actionUserApplicationGet, byID, "user.application_list")
	})
}

// TestUserApplications_GranularScopes_DeclaredAndRemoved declares fine-grained
// permissions on an application as it is created, replaces them and removes
// them, which GitLab 19.7 allows while its feature flag is on.
func TestUserApplications_GranularScopes_DeclaredAndRemoved(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.GitLabAtLeast(19, 7)))
	fixture.PinFeature(e, granularOAuthTokensFlag, true)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("oauth-grant"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)

		created := harness.Do[users.UserApplicationOutput](s, actionUserApplicationCreate, map[string]any{
			"name": e.Name("oauth-grant"), "redirect_uri": "https://example.com/callback", "scopes": "api",
			"granular_scopes": []map[string]any{{"access": fixture.AccessUser, "permissions": []string{"read_user"}}},
		})
		if created.ID == 0 {
			e.T.Fatalf("application_create answered %+v, want an application", created)
		}
		e.Defer("oauth application", func(ctx context.Context) error {
			_, err := e.Client().GL().Applications.DeleteApplication(created.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})
		if len(created.GranularScopes) != 1 || !slices.Equal(created.GranularScopes[0].Permissions, []string{"read_user"}) {
			e.T.Errorf("application_create answered the grant %+v, want read_user on the user", created.GranularScopes)
		}
		byID := map[string]any{"id": created.ID}

		replaced := harness.Do[users.UserApplicationOutput](s, actionUserApplicationUpdate, withParams(byID, map[string]any{
			"granular_scopes": []map[string]any{{"access": "selected_memberships", "permissions": []string{"read_project"}, "project_ids": []int64{project.ID}}},
		}))
		if len(replaced.GranularScopes) != 1 || replaced.GranularScopes[0].ProjectID != project.ID {
			e.T.Errorf("application_update answered the grant %+v, want project %d alone", replaced.GranularScopes, project.ID)
		}

		harness.DoVoid(s, actionUserApplicationUpdate, withParams(byID, map[string]any{"granular_scopes": []any{}}))
		emptied := harness.Do[users.UserApplicationOutput](s, actionUserApplicationGet, byID)
		if len(emptied.GranularScopes) != 0 {
			e.T.Errorf("application_get answered the grant %+v after its removal, want none", emptied.GranularScopes)
		}

		harness.DoVoid(s, actionUserApplicationDelete, byID)
	})
}
