// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// users_test.go covers the two halves of the user actions a license adds: the
// auditors filter of the user listing, and the expiry and rotation deadline of
// the authentication token a runner is created with.

package ee

import (
	"context"
	"net/http"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The user actions whose licensed inputs this file drives.
const (
	actionUserList         harness.ActionID = "user.list"
	actionUserCreateRunner harness.ActionID = "user.create_runner"
)

// asAuditor creates the fixture user as an auditor, which an instance without
// a Premium license ignores.
func asAuditor(opts *gl.CreateUserOptions) { opts.Auditor = new(true) }

// TestUserList_Auditors_ListsAuditorsAlone searches the users for the prefix
// an auditor and an ordinary account share, on every surface, and checks that
// the auditors filter leaves the auditor alone.
func TestUserList_Auditors_ListsAuditorsAlone(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	auditor := fixture.NewUser(e, "auditor", asAuditor)
	plain := fixture.NewUser(e, "notauditor")

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		for _, tc := range []struct {
			name string
			user fixture.User
			want int
		}{
			{"an auditor", auditor, 1},
			{"an ordinary account", plain, 0},
		} {
			e.Run(tc.name, func(e *harness.Env) {
				listed := harness.Do[users.ListOutput](s.In(e), actionUserList, map[string]any{"username": tc.user.Username, "auditors": true})
				if len(listed.Users) != tc.want {
					e.T.Errorf("the auditors named %q are %+v, want %d of them", tc.user.Username, listed.Users, tc.want)
				}
			})
		}
	})
}

// TestUserCreateRunner_TokenTimes_BoundTheToken creates an instance runner on
// every surface with an expiry and a rotation deadline for its token, checks
// the answer carries the expiry that was asked for, and that a deadline after
// the expiry is refused before GitLab is asked. GitLab reads both from 18.10,
// and the server refuses them for an older instance.
func TestUserCreateRunner_TokenTimes_BoundTheToken(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin, harness.GitLabAtLeast(18, 10)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		expires := time.Now().UTC().Add(48 * time.Hour).Truncate(time.Second)
		params := map[string]any{"runner_type": "instance_type", "description": e.Name("runner"), "token_expires_at": expires.Format(time.RFC3339)}

		harness.ExpectToolError(s, actionUserCreateRunner,
			withParams(params, map[string]any{"token_rotation_deadline": expires.Add(time.Hour).Format(time.RFC3339)}), "token_rotation_deadline")

		minted := harness.Do[users.UserRunnerOutput](s, actionUserCreateRunner,
			withParams(params, map[string]any{"token_rotation_deadline": expires.Add(-24 * time.Hour).Format(time.RFC3339)}))
		e.Defer("runner with an expiring token", func(ctx context.Context) error {
			_, err := e.Client().GL().Runners.RemoveRunner(minted.ID, gl.WithContext(ctx))
			if err != nil && !fixture.IsStatus(err, http.StatusNotFound) {
				return err
			}
			return nil
		})
		got, err := time.Parse(time.RFC3339, minted.TokenExpiresAt)
		if err != nil || !got.Equal(expires) {
			e.T.Errorf("create_runner answered a token expiring at %q (%v), want %s", minted.TokenExpiresAt, err, expires)
		}
	})
}
