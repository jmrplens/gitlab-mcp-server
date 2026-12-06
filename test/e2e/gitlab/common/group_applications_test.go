// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// group_applications_test.go covers the OAuth applications a group owns,
// from create to delete, on a fresh group: the create answers the client
// secret, the read and the listing find the application without it, the
// update renames it and replaces its scopes, and after the delete the read
// is refused. GitLab mounts the five routes from 19.6 as Free code, so any
// instance a complete run boots serves them.

package common

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/groupapplications"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestGroupApplications_CreateReadUpdateDelete runs a group application's
// whole life on every surface, each in a group of its own, and holds the
// secret to the create's answer alone.
func TestGroupApplications_CreateReadUpdateDelete(t *testing.T) {
	// lib/api/group_applications.rb is mounted from GitLab 19.6.
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 6)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("grpapps"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		name := e.Name("group-oauth-app")
		inGroup := map[string]any{"group_id": group.IDParam()}

		created := harness.Do[groupapplications.Output](s, actionGroupApplicationCreate, withParams(inGroup, map[string]any{
			"name": name, "redirect_uri": "https://example.com/callback", "scopes": "read_user", "confidential": true,
		}))
		if created.ID != 0 {
			e.Defer("group oauth application", func(ctx context.Context) error {
				_, err := e.Client().GL().GroupApplications.DeleteGroupApplication(group.ID, created.ID, gl.WithContext(ctx))
				if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
					return err
				}
				return nil
			})
		}
		if created.ID == 0 || created.Secret == "" || created.ApplicationID == "" {
			e.T.Fatalf("%s answered %s, want an application with its client ID and secret", actionGroupApplicationCreate, describeApplication(created))
		}
		byID := withParams(inGroup, map[string]any{"application_id": created.ID})

		got := harness.Do[groupapplications.Output](s, actionGroupApplicationGet, byID)
		if got.ApplicationName != name || got.Secret != "" {
			e.T.Errorf("%s answered %s, want %q with no secret", actionGroupApplicationGet, describeApplication(got), name)
		}
		listed := harness.Do[groupapplications.ListOutput](s, actionGroupApplicationList, withParams(inGroup, map[string]any{"per_page": 100}))
		at := slices.IndexFunc(listed.Applications, func(a groupapplications.Output) bool { return a.ID == created.ID })
		if at < 0 {
			e.T.Errorf("the group's applications do not hold application %d", created.ID)
		} else if listed.Applications[at].Secret != "" {
			e.T.Errorf("%s published the secret of application %d", actionGroupApplicationList, created.ID)
		}

		renamed := name + "-renamed"
		updated := harness.Do[groupapplications.Output](s, actionGroupApplicationUpdate, withParams(byID, map[string]any{"name": renamed, "scopes": "read_user openid"}))
		if updated.ApplicationName != renamed || !slices.Contains(updated.Scopes, "openid") || updated.Secret != "" {
			e.T.Errorf("%s answered %s, want %q with the openid scope and no secret", actionGroupApplicationUpdate, describeApplication(updated), renamed)
		}

		harness.DoVoid(s, actionGroupApplicationDelete, byID)
		// The read after the delete is GitLab's 404, and its not-found card's
		// hint names the listing inside a sentence, which the server resolves
		// for each surface, so the expectation comes from the session.
		mention := s.NextStepMention(actionGroupApplicationList)
		if gone := harness.Refused(s, actionGroupApplicationGet, byID, harness.FailureNotFound); !strings.Contains(gone, mention) {
			e.T.Errorf("%s answered %s, want the not-found hint to name %s", actionGroupApplicationGet, gone, mention)
		}
	})
}

// describeApplication names the fields of an application a failure reports,
// and only whether it carries a secret: a failing assertion must not write
// the OAuth client secret into the run's log.
func describeApplication(app groupapplications.Output) string {
	return fmt.Sprintf("{id:%d application_id:%q application_name:%q scopes:%v secret_present:%t}",
		app.ID, app.ApplicationID, app.ApplicationName, app.Scopes, app.Secret != "")
}
