// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// pending_invitations_test.go covers the update and the delete of one pending
// invitation, the project's and the group's: the route each sends, the body an
// update carries and what it leaves out, the refusals before any request and
// the hints a GitLab refusal carries, the context each request carries, and
// the card an update renders.
package invites

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// updatedInvitationJSON is the API::Entities::Invitation an update answers,
// with expires_at the date of the member's expiry as GitLab sends it.
const updatedInvitationJSON = `{"access_level":40,"created_at":"2026-11-01T10:00:00Z","expires_at":"2026-12-31",` +
	`"invite_email":"new@example.com","invite_token":"tok-1","user_name":"","created_by_name":"Admin"}`

// TestUpdateInvitation_SendsThePutAndPublishesTheInvitation holds both
// updates to their route, the scope and the address each escaped into its own
// segment, to a body naming exactly what the caller set, and to every field of
// the entity GitLab answers, the token included.
func TestUpdateInvitation_SendsThePutAndPublishesTheInvitation(t *testing.T) {
	level := 40
	expires := "2026-12-31"
	role := int64(9)
	tests := []struct {
		name     string
		call     func(context.Context, *gitlabclient.Client) (InvitationOutput, error)
		wantPath string
	}{
		{name: "project", wantPath: "/api/v4/projects/group%2Fproject/invitations/new@example.com", call: func(ctx context.Context, client *gitlabclient.Client) (InvitationOutput, error) {
			return UpdateProjectInvitation(ctx, client, UpdateProjectInvitationInput{ProjectID: "group/project", Email: "new@example.com", AccessLevel: &level, ExpiresAt: &expires, MemberRoleID: &role})
		}},
		{name: "group", wantPath: "/api/v4/groups/7/invitations/new@example.com", call: func(ctx context.Context, client *gitlabclient.Client) (InvitationOutput, error) {
			return UpdateGroupInvitation(ctx, client, UpdateGroupInvitationInput{GroupID: "7", Email: "new@example.com", AccessLevel: &level, ExpiresAt: &expires, MemberRoleID: &role})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			var gotBody map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.EscapedPath()
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &gotBody); err != nil {
					t.Errorf("decode body %q: %v", raw, err)
				}
				testutil.RespondJSON(w, http.StatusOK, updatedInvitationJSON)
			}))
			out, err := tt.call(t.Context(), client)
			if err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if gotMethod != http.MethodPut || gotPath != tt.wantPath {
				t.Errorf("request = %s %s, want PUT %s", gotMethod, gotPath, tt.wantPath)
			}
			wantBody := map[string]any{"access_level": float64(40), "expires_at": "2026-12-31", "member_role_id": float64(9)}
			if !reflect.DeepEqual(gotBody, wantBody) {
				t.Errorf("body = %v, want %v", gotBody, wantBody)
			}
			want := PendingInviteOutput{
				InviteEmail: "new@example.com", InviteToken: "tok-1", AccessLevel: 40, CreatedByName: "Admin",
				CreatedAt: "2026-11-01T10:00:00Z", ExpiresAt: "2026-12-31",
			}
			if !reflect.DeepEqual(out.PendingInviteOutput, want) {
				t.Errorf("output = %+v, want %+v", out.PendingInviteOutput, want)
			}
		})
	}
}

// TestUpdateInvitation_SendsOnlyWhatTheCallerSet verifies an empty expires_at
// is sent as JSON null, which GitLab reads as removing the expiry, and that
// each of the three changes alone is enough to send an update naming it and
// nothing else.
func TestUpdateInvitation_SendsOnlyWhatTheCallerSet(t *testing.T) {
	noExpiry, level, role := "", 30, int64(12)
	tests := []struct {
		name  string
		input UpdateGroupInvitationInput
		want  map[string]any
	}{
		{"expiry removed and role", UpdateGroupInvitationInput{ExpiresAt: &noExpiry, MemberRoleID: &role}, map[string]any{"expires_at": nil, "member_role_id": float64(12)}},
		{"expiry alone", UpdateGroupInvitationInput{ExpiresAt: &noExpiry}, map[string]any{"expires_at": nil}},
		{"role alone", UpdateGroupInvitationInput{MemberRoleID: &role}, map[string]any{"member_role_id": float64(12)}},
		{"level alone", UpdateGroupInvitationInput{AccessLevel: &level}, map[string]any{"access_level": float64(30)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBody map[string]any
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				if err := json.Unmarshal(raw, &gotBody); err != nil {
					t.Errorf("decode body %q: %v", raw, err)
				}
				testutil.RespondJSON(w, http.StatusOK, updatedInvitationJSON)
			}))
			tt.input.GroupID, tt.input.Email = "7", "a@example.com"
			if _, err := UpdateGroupInvitation(t.Context(), client, tt.input); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if !reflect.DeepEqual(gotBody, tt.want) {
				t.Errorf("body = %v, want %v", gotBody, tt.want)
			}
		})
	}
}

// TestPendingInvitationWrites_RequestNotBuilt_EndsTheWrite verifies a request
// the client refuses to build ends each write with that error under its own
// operation, the write's one request being the refused one.
func TestPendingInvitationWrites_RequestNotBuilt_EndsTheWrite(t *testing.T) {
	level := 30
	tests := []struct {
		op, method, path string
		call             func(context.Context, *gitlabclient.Client) error
	}{
		{op: "project_invite_update", method: http.MethodPut, path: "/api/v4/projects/1/invitations/a@example%2Ecom", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateProjectInvitation(ctx, client, UpdateProjectInvitationInput{ProjectID: "1", Email: "a@example.com", AccessLevel: &level})
			return err
		}},
		{op: "group_invite_update", method: http.MethodPut, path: "/api/v4/groups/1/invitations/a@example%2Ecom", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateGroupInvitation(ctx, client, UpdateGroupInvitationInput{GroupID: "1", Email: "a@example.com", AccessLevel: &level})
			return err
		}},
		{op: "project_invite_delete", method: http.MethodDelete, path: "/api/v4/projects/1/invitations/a@example%2Ecom", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteProjectInvitation(ctx, client, DeleteProjectInvitationInput{ProjectID: "1", Email: "a@example.com"})
		}},
		{op: "group_invite_delete", method: http.MethodDelete, path: "/api/v4/groups/1/invitations/a@example%2Ecom", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteGroupInvitation(ctx, client, DeleteGroupInvitationInput{GroupID: "1", Email: "a@example.com"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.op, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := tt.call(t.Context(), client)
			refused.AssertOnly(t, err, tt.method, tt.path)
			if err == nil || !strings.HasPrefix(err.Error(), tt.op+":") {
				t.Errorf("error = %v, want it under %q", err, tt.op)
			}
		})
	}
}

// TestDeleteInvitation_SendsTheDelete holds both deletes to their route and to
// the 204 GitLab answers.
func TestDeleteInvitation_SendsTheDelete(t *testing.T) {
	tests := []struct {
		name     string
		call     func(context.Context, *gitlabclient.Client) error
		wantPath string
	}{
		{name: "project", wantPath: "/api/v4/projects/42/invitations/a%2Fb+c@example.com", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteProjectInvitation(ctx, client, DeleteProjectInvitationInput{ProjectID: "42", Email: "a/b+c@example.com"})
		}},
		{name: "group", wantPath: "/api/v4/groups/platform%2Fbackend/invitations/a%2Fb+c@example.com", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteGroupInvitation(ctx, client, DeleteGroupInvitationInput{GroupID: "platform/backend", Email: "a/b+c@example.com"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMethod, gotPath string
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod, gotPath = r.Method, r.URL.EscapedPath()
				w.WriteHeader(http.StatusNoContent)
			}))
			if err := tt.call(t.Context(), client); err != nil {
				t.Fatalf(fmtUnexpErr, err)
			}
			if gotMethod != http.MethodDelete || gotPath != tt.wantPath {
				t.Errorf("request = %s %s, want DELETE %s", gotMethod, gotPath, tt.wantPath)
			}
		})
	}
}

// TestPendingInvitationWrites_Errors covers the refusals of the four writes:
// each missing identifier, an update naming nothing to change and an expiry
// that is no date, all before any request; a permission refusal answered with
// the role the scope needs; a 404 answered with what GitLab finds an
// invitation by; and the status each write documents with its own hint.
func TestPendingInvitationWrites_Errors(t *testing.T) {
	level := 30
	badDate := "next week"
	updateProject := func(in UpdateProjectInvitationInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateProjectInvitation(ctx, client, in)
			return err
		}
	}
	updateGroup := func(in UpdateGroupInvitationInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateGroupInvitation(ctx, client, in)
			return err
		}
	}
	deleteProject := func(in DeleteProjectInvitationInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteProjectInvitation(ctx, client, in)
		}
	}
	deleteGroup := func(in DeleteGroupInvitationInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteGroupInvitation(ctx, client, in)
		}
	}
	tests := []struct {
		name     string
		call     func(context.Context, *gitlabclient.Client) error
		status   int
		wantText string
	}{
		{name: "update project missing project_id", call: updateProject(UpdateProjectInvitationInput{Email: "a@example.com", AccessLevel: &level}), wantText: "project_id"},
		{name: "update group missing group_id", call: updateGroup(UpdateGroupInvitationInput{Email: "a@example.com", AccessLevel: &level}), wantText: "group_id"},
		{name: "update missing email", call: updateProject(UpdateProjectInvitationInput{ProjectID: "1", AccessLevel: &level}), wantText: "email"},
		{name: "update naming nothing", call: updateGroup(UpdateGroupInvitationInput{GroupID: "1", Email: "a@example.com"}), wantText: "access_level, expires_at or member_role_id"},
		{name: "update expiry no date", call: updateProject(UpdateProjectInvitationInput{ProjectID: "1", Email: "a@example.com", ExpiresAt: &badDate}), wantText: "YYYY-MM-DD"},
		{name: "delete project missing project_id", call: deleteProject(DeleteProjectInvitationInput{Email: "a@example.com"}), wantText: "project_id"},
		{name: "delete group missing email", call: deleteGroup(DeleteGroupInvitationInput{GroupID: "1"}), wantText: "email"},
		{name: "update project forbidden", call: updateProject(UpdateProjectInvitationInput{ProjectID: "1", Email: "a@example.com", AccessLevel: &level}), status: http.StatusForbidden, wantText: "Maintainer or Owner"},
		{name: "update group forbidden", call: updateGroup(UpdateGroupInvitationInput{GroupID: "1", Email: "a@example.com", AccessLevel: &level}), status: http.StatusForbidden, wantText: "Owner role on the group"},
		{name: "update not found", call: updateProject(UpdateProjectInvitationInput{ProjectID: "1", Email: "a@example.com", AccessLevel: &level}), status: http.StatusNotFound, wantText: "exact address"},
		{name: "update bad request", call: updateGroup(UpdateGroupInvitationInput{GroupID: "1", Email: "a@example.com", AccessLevel: &level}), status: http.StatusBadRequest, wantText: "a level the update of an invitation takes (10=Guest"},
		{name: "update server error", call: updateProject(UpdateProjectInvitationInput{ProjectID: "1", Email: "a@example.com", AccessLevel: &level}), status: http.StatusInternalServerError, wantText: "project_invite_update"},
		{name: "delete forbidden", call: deleteGroup(DeleteGroupInvitationInput{GroupID: "1", Email: "a@example.com"}), status: http.StatusForbidden, wantText: "Owner role on the group"},
		{name: "delete not found", call: deleteProject(DeleteProjectInvitationInput{ProjectID: "1", Email: "a@example.com"}), status: http.StatusNotFound, wantText: "exact address"},
		{name: "delete conflict", call: deleteProject(DeleteProjectInvitationInput{ProjectID: "1", Email: "a@example.com"}), status: http.StatusConflict, wantText: "accepted meanwhile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil || !strings.Contains(err.Error(), tt.wantText) {
				t.Fatalf("error = %v, want one naming %q", err, tt.wantText)
			}
			if tt.status == 0 && requests.Load() != 0 {
				t.Errorf("sent %d requests for an input the write refuses", requests.Load())
			}
		})
	}
}

// TestPendingInvitationWrites_CarryTheCallersContext holds each write's
// request to the handler's context: a context that ends when the request
// arrives ends the call, and a context already ended sends nothing.
func TestPendingInvitationWrites_CarryTheCallersContext(t *testing.T) {
	level := 30
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "update project", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateProjectInvitation(ctx, client, UpdateProjectInvitationInput{ProjectID: "1", Email: "a@example.com", AccessLevel: &level})
			return err
		}},
		{name: "update group", call: func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := UpdateGroupInvitation(ctx, client, UpdateGroupInvitationInput{GroupID: "1", Email: "a@example.com", AccessLevel: &level})
			return err
		}},
		{name: "delete project", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteProjectInvitation(ctx, client, DeleteProjectInvitationInput{ProjectID: "1", Email: "a@example.com"})
		}},
		{name: "delete group", call: func(ctx context.Context, client *gitlabclient.Client) error {
			return DeleteGroupInvitation(ctx, client, DeleteGroupInvitationInput{GroupID: "1", Email: "a@example.com"})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, updatedInvitationJSON)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
		t.Run(tt.name+" already cancelled", func(t *testing.T) {
			var requests atomic.Int32
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			if err := tt.call(testutil.CancelledCtx(t), client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v on a cancelled context, want context.Canceled", err)
			}
			if requests.Load() != 0 {
				t.Errorf("sent %d requests on a cancelled context", requests.Load())
			}
		})
	}
}

// TestFormatInvitationMarkdownString verifies the card an update renders: the
// address escaped, the level named, and the token, a live credential, absent.
func TestFormatInvitationMarkdownString(t *testing.T) {
	got := FormatInvitationMarkdownString(InvitationOutput{
		InviteEmail: "a|b@example.com", InviteToken: "tok-secret", AccessLevel: 40, CreatedByName: "Admin",
		CreatedAt: "2026-11-01T10:00:00Z", ExpiresAt: "2026-12-31T00:00:00Z",
	})
	for _, want := range []string{"## Invitation", "a&#124;b", "Maintainer (40)", "Admin", "access.invite_list_project"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("card lacks %q:\n%s", want, got)
			}
		})
	}
	if strings.Contains(got, "tok-secret") {
		t.Errorf("card carries the invitation token:\n%s", got)
	}
}

// TestInviteUpdateSpecs_PublishTheirLevelsAndTheRule holds the two updates'
// schemas to the levels the route takes and to the rule that one of the three
// changes is named, which the catalog reads. A pending invitation to a group
// cannot be lowered to Minimal access, which the invitation itself grants
// there: GitLab answers the update's 5 with 400.
func TestInviteUpdateSpecs_PublishTheirLevelsAndTheRule(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(nil) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	roles := []string{"10", "15", "20", "25", "30", "40", "50"}
	testutil.AssertInputEnums(t, schemas, map[string][]string{
		"invite_project.access_level":        roles,
		"invite_group.access_level":          append([]string{"5"}, roles...),
		"invite_update_project.access_level": roles,
		"invite_update_group.access_level":   roles,
	})
	for _, spec := range ActionSpecs(nil) {
		if !strings.HasPrefix(spec.Name, "invite_update_") {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			var sawLevels, sawRule bool
			for _, override := range spec.InputSchemaOverrides {
				_, isRule := override.Values["anyOf"]
				sawLevels = sawLevels || override.PropertyPath == "access_level"
				sawRule = sawRule || isRule
			}
			if !sawLevels || !sawRule {
				t.Errorf("%s overrides = %+v, want the access levels and the anyOf rule", spec.Name, spec.InputSchemaOverrides)
			}
			if spec.Destructive {
				t.Errorf("%s is destructive, want an update that is not", spec.Name)
			}
		})
	}
}

// TestInviteDeleteSpecs_AreDestructive holds the two deletes to the
// destructive classification, on the spec and on its route: the invitation
// link already sent stops working and no call brings it back.
func TestInviteDeleteSpecs_AreDestructive(t *testing.T) {
	for _, spec := range ActionSpecs(nil) {
		if !strings.HasPrefix(spec.Name, "invite_delete_") {
			continue
		}
		t.Run(spec.Name, func(t *testing.T) {
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s destructive = %t, route %t, want both: the link already sent stops working", spec.Name, spec.Destructive, spec.Route.Destructive)
			}
		})
	}
}
