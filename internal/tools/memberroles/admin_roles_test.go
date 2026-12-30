// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// admin_roles_test.go covers the three admin role actions: the list, create
// and delete of GET, POST and DELETE /admin_member_roles, the body the create
// sends, the permissions read off the captured answer, the refusals and their
// hints, the context each request carries, and the Markdown of both outputs.
package memberroles

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// adminRolesRoute is the route the list and the create send.
const adminRolesRoute = "/api/v4/admin_member_roles"

// adminRoleJSON is an admin role as API::Entities::MemberRole sends it: no
// group, no base access level, and the admin permissions it grants among the
// member role permissions it does not.
const adminRoleJSON = `{"id":7,"name":"Support Auditor","description":"Reads users","group_id":null,"base_access_level":null,` +
	`"read_code":false,"read_admin_users":true,"read_admin_groups":false,"read_admin_cicd":true}`

// TestListAdmin_Success_ReadsTheRolesAndTheirAdminPermissions holds the list
// to the route GitLab mounts and to the admin permissions client-go does not
// model, which reach the caller off the captured answer.
func TestListAdmin_Success_ReadsTheRolesAndTheirAdminPermissions(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+adminRolesRoute, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `[`+adminRoleJSON+`]`)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := ListAdmin(t.Context(), client, ListAdminInput{})
	if err != nil {
		t.Fatalf("ListAdmin() error: %v", err)
	}
	if len(out.Roles) != 1 {
		t.Fatalf("got %d roles, want 1", len(out.Roles))
	}
	role := out.Roles[0]
	if role.ID != 7 || role.Name != "Support Auditor" || role.BaseAccessLevel != 0 || role.GroupID != 0 {
		t.Errorf("role = %+v, want admin role 7 with no base level and no group", role)
	}
	if role.ReadAdminUsers == nil || !*role.ReadAdminUsers || role.ReadAdminCICD == nil || !*role.ReadAdminCICD {
		t.Errorf("read_admin_users = %v and read_admin_cicd = %v, want both true", role.ReadAdminUsers, role.ReadAdminCICD)
	}
	if role.ReadAdminGroups == nil || *role.ReadAdminGroups {
		t.Errorf("read_admin_groups = %v, want false as sent", role.ReadAdminGroups)
	}
}

// TestCreateAdmin_Success_SendsOnlyWhatTheCallerGave holds the create to its
// route and to a body carrying the name, the description and the permissions
// given, and nothing the caller left out, so GitLab applies its own defaults.
func TestCreateAdmin_Success_SendsOnlyWhatTheCallerGave(t *testing.T) {
	var body map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+adminRolesRoute, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("the create body %q is not JSON: %v", raw, err)
		}
		testutil.RespondJSON(w, http.StatusCreated, adminRoleJSON)
	})
	client := testutil.NewTestClient(t, mux)

	out, err := CreateAdmin(t.Context(), client, CreateAdminInput{
		Name: "Support Auditor", Description: "Reads users",
		ReadAdminUsers: new(true), ReadAdminGroups: new(false),
	})
	if err != nil {
		t.Fatalf("CreateAdmin() error: %v", err)
	}
	want := map[string]any{"name": "Support Auditor", "description": "Reads users", "read_admin_users": true, "read_admin_groups": false}
	if len(body) != len(want) {
		t.Errorf("body = %v, want exactly %v", body, want)
	}
	for key, value := range want {
		t.Run(key, func(t *testing.T) {
			if body[key] != value {
				t.Errorf("body[%q] = %v, want %v", key, body[key], value)
			}
		})
	}
	if out.ID != 7 || out.ReadAdminUsers == nil || !*out.ReadAdminUsers {
		t.Errorf("output = %+v, want admin role 7 granting read_admin_users", out)
	}
}

// TestCreateAdmin_EveryPermissionReachesTheRequest holds each of the six admin
// permissions the route declares to the key GitLab reads it under.
func TestCreateAdmin_EveryPermissionReachesTheRequest(t *testing.T) {
	var body map[string]any
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		testutil.RespondJSON(w, http.StatusCreated, adminRoleJSON)
	}))

	_, err := CreateAdmin(t.Context(), client, CreateAdminInput{
		ReadAdminCICD: new(true), ReadAdminGroups: new(true), ReadAdminMonitoring: new(true),
		ReadAdminProjects: new(true), ReadAdminSubscription: new(true), ReadAdminUsers: new(true),
	})
	if err != nil {
		t.Fatalf("CreateAdmin() error: %v", err)
	}
	for _, key := range []string{
		"read_admin_cicd", "read_admin_groups", "read_admin_monitoring",
		"read_admin_projects", "read_admin_subscription", "read_admin_users",
	} {
		t.Run(key, func(t *testing.T) {
			if body[key] != true {
				t.Errorf("body[%q] = %v, want true", key, body[key])
			}
		})
	}
	if _, named := body["name"]; named {
		t.Errorf("body = %v, want no name when the caller gave none", body)
	}
}

// TestDeleteAdmin_Success holds the delete to the route that names the role.
func TestDeleteAdmin_Success(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE "+adminRolesRoute+"/7", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	client := testutil.NewTestClient(t, mux)

	if err := DeleteAdmin(t.Context(), client, DeleteAdminInput{MemberRoleID: 7}); err != nil {
		t.Fatalf("DeleteAdmin() error: %v", err)
	}
}

// TestDeleteAdmin_MissingMemberRoleID_SendsNothing verifies the delete refuses
// a zero ID before any request.
func TestDeleteAdmin_MissingMemberRoleID_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))

	err := DeleteAdmin(t.Context(), client, DeleteAdminInput{})
	if err == nil || !strings.Contains(err.Error(), "member_role_id") {
		t.Fatalf("error = %v, want one naming member_role_id", err)
	}
}

// TestAdminRoles_Refusals_CarryTheirHints drives each action against each
// refusal it gives a hint for, and one it does not, and holds the error to
// the words the hint is there to say.
func TestAdminRoles_Refusals_CarryTheirHints(t *testing.T) {
	list := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := ListAdmin(ctx, c, ListAdminInput{})
		return err
	}
	create := func(ctx context.Context, c *gitlabclient.Client) error {
		_, err := CreateAdmin(ctx, c, CreateAdminInput{Name: "r"})
		return err
	}
	remove := func(ctx context.Context, c *gitlabclient.Client) error {
		return DeleteAdmin(ctx, c, DeleteAdminInput{MemberRoleID: 7})
	}
	tests := []struct {
		name    string
		call    func(context.Context, *gitlabclient.Client) error
		status  int
		want    string
		unwants string
	}{
		{name: "list forbidden", call: list, status: http.StatusForbidden, want: "administrator token"},
		{name: "list server error", call: list, status: http.StatusInternalServerError, want: "list admin roles", unwants: "administrator token"},
		{name: "create forbidden", call: create, status: http.StatusForbidden, want: "administrator token"},
		{name: "create bad request", call: create, status: http.StatusBadRequest, want: "at least one of read_admin_cicd"},
		{name: "create server error", call: create, status: http.StatusInternalServerError, want: "create admin role", unwants: "at least one"},
		{name: "delete forbidden", call: remove, status: http.StatusForbidden, want: "administrator token"},
		{name: "delete bad request", call: remove, status: http.StatusBadRequest, want: "security policy"},
		{name: "delete not found", call: remove, status: http.StatusNotFound, want: "member_role.list_admin"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			err := tt.call(t.Context(), client)
			if err == nil {
				t.Fatalf("no error for a %d answer", tt.status)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error = %v, want it to say %q", err, tt.want)
			}
			if tt.unwants != "" && strings.Contains(err.Error(), tt.unwants) {
				t.Errorf("error = %v, want it not to say %q", err, tt.unwants)
			}
		})
	}
}

// TestAdminRoles_CancelledContext_SendsNothing verifies each action returns
// the context's error when it is called with a context already cancelled.
func TestAdminRoles_CancelledContext_SendsNothing(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	ctx := testutil.CancelledCtx(t)
	for name, call := range adminRoleCalls() {
		t.Run(name, func(t *testing.T) {
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want context.Canceled", err)
			}
		})
	}
}

// TestAdminRoles_Requests_CarryTheHandlersContext proves each action sends
// its request with the caller's context: the context ends when the request
// reaches the mock, so the action returns context.Canceled only if the
// request was sent with it.
func TestAdminRoles_Requests_CarryTheHandlersContext(t *testing.T) {
	for name, call := range adminRoleCalls() {
		t.Run(name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, adminRoleJSON)
			})
			if err := call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Fatalf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// TestAdminRoles_RequestNotBuilt_EndsTheAction verifies a request the client
// refuses to build ends each action with that error under its own operation,
// the action's one request being the refused one.
func TestAdminRoles_RequestNotBuilt_EndsTheAction(t *testing.T) {
	want := map[string]struct{ op, method, path string }{
		"list":   {opListAdminRoles, http.MethodGet, adminRolesRoute},
		"create": {opCreateAdminRole, http.MethodPost, adminRolesRoute},
		"delete": {opDeleteAdminRole, http.MethodDelete, adminRolesRoute + "/7"},
	}
	for name, call := range adminRoleCalls() {
		t.Run(name, func(t *testing.T) {
			client, refused := testutil.NewRefusingClient(t)
			err := call(t.Context(), client)
			refused.AssertOnly(t, err, want[name].method, want[name].path)
			if err == nil || !strings.HasPrefix(err.Error(), want[name].op+":") {
				t.Errorf("error = %v, want it under %q", err, want[name].op)
			}
		})
	}
}

// TestAdminRoles_UnreadableCapture_IsAnError verifies an answer the SDK
// decodes and the capture reader cannot hold is reported rather than
// published without its admin permissions.
func TestAdminRoles_UnreadableCapture_IsAnError(t *testing.T) {
	tests := []struct {
		name string
		body string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{name: "list", body: `[{"id":7,"read_admin_users":"yes"}]`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListAdmin(ctx, c, ListAdminInput{})
			return err
		}},
		{name: "create", body: `{"id":7,"read_admin_users":"yes"}`, call: func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateAdmin(ctx, c, CreateAdminInput{})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, tt.body)
			}))
			if err := tt.call(t.Context(), client); err == nil {
				t.Fatal("no error for an answer whose admin permission is not a Boolean")
			}
		})
	}
}

// adminRoleCalls calls each admin role action with valid input.
func adminRoleCalls() map[string]func(context.Context, *gitlabclient.Client) error {
	return map[string]func(context.Context, *gitlabclient.Client) error{
		"list": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := ListAdmin(ctx, c, ListAdminInput{})
			return err
		},
		"create": func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := CreateAdmin(ctx, c, CreateAdminInput{ReadAdminUsers: new(true)})
			return err
		},
		"delete": func(ctx context.Context, c *gitlabclient.Client) error {
			return DeleteAdmin(ctx, c, DeleteAdminInput{MemberRoleID: 7})
		},
	}
}

// TestFormatAdminOutputMarkdown_NamesTheRoleAndItsPermissions verifies the
// card of an admin role prints its name, its description and the Admin area
// permissions it grants, no base access level, and suggests the admin list.
func TestFormatAdminOutputMarkdown_NamesTheRoleAndItsPermissions(t *testing.T) {
	md := FormatAdminOutputMarkdown(AdminOutput{
		ID: 7, Name: "Support | Auditor", Description: "Reads users",
		ReadAdminUsers: new(true), ReadAdminGroups: new(false),
	})
	for _, want := range []string{"Admin Role #7", "Reads users", "Read Admin Users", actionMRListAdmin} {
		t.Run("holds "+want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("card lacks %q:\n%s", want, md)
			}
		})
	}
	for _, unwanted := range []string{"Base Access Level", "Read Admin Groups"} {
		t.Run("leaves out "+unwanted, func(t *testing.T) {
			if strings.Contains(md, unwanted) {
				t.Errorf("card holds %q:\n%s", unwanted, md)
			}
		})
	}
	if FormatAdminOutputMarkdown(AdminOutput{}) != "" {
		t.Error("an admin role with no ID rendered a card")
	}
}

// TestFormatAdminListMarkdown_ListsEachRoleWithItsPermissions verifies the
// list prints one escaped row per role with the permissions it grants, a dash
// for a role that grants none, an empty message for no roles, and suggests the
// admin create.
func TestFormatAdminListMarkdown_ListsEachRoleWithItsPermissions(t *testing.T) {
	md := FormatAdminListMarkdown(AdminListOutput{Roles: []Output{
		{ID: 7, Name: "Support | Auditor", ReadAdminUsers: new(true), ReadAdminCICD: new(true)},
		{ID: 8, Name: "Empty"},
	}})
	for _, want := range []string{
		"Admin Roles", "Support &#124; Auditor", "Read Admin CI/CD, Read Admin Users", "| 8 | Empty | - |", actionMRCreateAdmin,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(md, want) {
				t.Errorf("list lacks %q:\n%s", want, md)
			}
		})
	}
	if empty := FormatAdminListMarkdown(AdminListOutput{}); !strings.Contains(empty, "admin roles") {
		t.Errorf("empty list = %q, want the empty message naming admin roles", empty)
	}
}

// TestAdminFormatters_AreRegistered verifies the registry answers both admin
// outputs with their own formatter rather than the member role one.
func TestAdminFormatters_AreRegistered(t *testing.T) {
	for name, out := range map[string]any{
		"one":  AdminOutput{ID: 7, Name: "r"},
		"list": AdminListOutput{Roles: []Output{{ID: 7, Name: "r"}}},
	} {
		t.Run(name, func(t *testing.T) {
			if toolutil.MarkdownForResult(out) == nil {
				t.Fatalf("no formatter answered the admin %s output", name)
			}
		})
	}
}
