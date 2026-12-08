// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// groupcredentials_test.go pins that a self-managed instance is not served
// the group credentials inventory. GitLab serves every route under
// /groups/:id/manage on GitLab.com alone (ee/lib/api/manage/groups.rb answers
// not_found! unless the group_credentials_inventory SaaS feature is
// available), so the catalog withholds the eight actions from a self-managed
// instance whatever its tier (issue 2002).
//
// It sits in the common package so both complete runs ask it: the Ultimate
// one, where the catalog alone withholds the inventory, and the Free one,
// where the tier would withhold it too and execute used to answer it as an
// action that needs Ultimate rather than one the catalog does not have.
//
// The actions are named by literal rather than by typed action IDs on
// purpose, as the Orbit scenario of the ee package names the Orbit group:
// they are absent from the catalog a self-managed instance builds, and a
// constant naming one would be refused by the static gate as not a catalog
// action, which is the very fact under test.

package common

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	dynamictools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dynamic"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The spellings the inventory has: the prefix of its action IDs on the
// dynamic surface, the prefix of its routes on gitlab_group on the meta
// surface, and the meta tool those routes would sit on.
const (
	credentialActionPrefix = "group.credential_"
	credentialRoutePrefix  = "credential_"
	metaGroupTool          = "gitlab_group"
)

// credentialIndividualTools are the eight tools the individual surface
// registers for the inventory on GitLab.com.
var credentialIndividualTools = []string{
	"gitlab_list_group_personal_access_tokens",
	"gitlab_list_group_ssh_keys",
	"gitlab_revoke_group_personal_access_token",
	"gitlab_delete_group_ssh_key",
	"gitlab_group_credential_list_resource_tokens",
	"gitlab_group_credential_revoke_resource_token",
	"gitlab_group_credential_rotate_resource_token",
	"gitlab_group_credential_rotate_pat",
}

// credentialRoutes are the eight actions of the inventory as GitLab.com is
// served them, without the prefix of the surface that names them: a route of
// gitlab_group on the meta surface after credentialRoutePrefix, an action ID
// on the dynamic one after credentialActionPrefix.
var credentialRoutes = []string{
	"list_pats",
	"list_ssh_keys",
	"revoke_pat",
	"delete_ssh_key",
	"list_resource_tokens",
	"revoke_resource_token",
	"rotate_resource_token",
	"rotate_pat",
}

// groupGetAction is an action every tier serves on gitlab_group,
// groupGetTool the tool the individual surface registers for it, and
// groupControlRoute a route of gitlab_group every tier serves on the meta
// surface: the positive controls that keep the listing and definition checks
// from passing on one that holds nothing.
const (
	groupGetAction    = "group.get"
	groupGetTool      = "gitlab_group_get"
	groupControlRoute = "transfer_locations"
)

// TestGroupCredentials_SelfManaged_ServesNoInventoryAction asks the binary
// on every surface whether it serves the credentials inventory, and checks
// that it does not: the individual surface registers none of its eight
// tools, the meta surface's gitlab_group carries none of its routes, and on
// the dynamic surface the listing holds none of its actions, find lists none
// of them and execute answers each as an action the catalog does not have.
//
// Replaces: TestEE_MetaGroupEnterpriseOperations
func TestGroupCredentials_SelfManaged_ServesNoInventoryAction(t *testing.T) {
	e := harness.New(t)
	if e.Client().IsGitLabDotCom() {
		e.Skipf("GitLab.com serves the group credentials inventory, and this scenario asserts its absence elsewhere")
	}

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		switch surface {
		case harness.SurfaceIndividual:
			assertNoCredentialTool(e, s)
		case harness.SurfaceMeta:
			assertNoCredentialRoute(e, s)
		case harness.SurfaceDynamic:
			assertCredentialActionUnknown(e, s)
		}
	})
}

// assertNoCredentialTool checks the individual surface's listing for the
// inventory's tools, held first to listing gitlab_group_get, which every tier
// serves, so a listing that holds nothing proves nothing.
func assertNoCredentialTool(e *harness.Env, s *harness.Session) {
	e.T.Helper()
	served := map[string]bool{}
	for _, tool := range s.Tools() {
		served[tool] = true
	}
	if !served[groupGetTool] {
		e.T.Fatalf("the individual session does not serve %s, so the absence of the inventory's tools says nothing", groupGetTool)
	}
	for _, tool := range credentialIndividualTools {
		if served[tool] {
			e.T.Errorf("the individual session serves %s on a self-managed instance, which answers its route with 404", tool)
		}
	}
}

// assertNoCredentialRoute checks the definition gitlab_group is listed with,
// its description and its input schema, for a route of the inventory. Each
// of the two is held first to naming transfer_locations, a route every tier
// serves, so a description or schema that names no route at all (a schema
// mode that drops the action enum, or a nil schema encoded as null)
// proves nothing rather than passing.
func assertNoCredentialRoute(e *harness.Env, s *harness.Session) {
	e.T.Helper()
	for _, tool := range s.ToolDefinitions() {
		if tool.Name != metaGroupTool {
			continue
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			e.T.Fatalf("encoding the %s input schema: %v", metaGroupTool, err)
		}
		if !strings.Contains(tool.Description, groupControlRoute) {
			e.T.Errorf("the meta session's %s description does not name the route %s, so the absence of the inventory's routes there says nothing", metaGroupTool, groupControlRoute)
		}
		if !strings.Contains(string(schema), groupControlRoute) {
			e.T.Errorf("the meta session's %s input schema does not name the route %s, so the absence of the inventory's routes there says nothing", metaGroupTool, groupControlRoute)
		}
		for _, text := range []string{tool.Description, string(schema)} {
			for _, route := range credentialRoutes {
				if strings.Contains(text, credentialRoutePrefix+route) {
					e.T.Errorf("the meta session's %s offers the route %s on a self-managed instance", metaGroupTool, credentialRoutePrefix+route)
				}
			}
		}
		return
	}
	e.T.Errorf("the meta session does not serve %s, so the absence of the inventory's routes says nothing", metaGroupTool)
}

// assertCredentialActionUnknown checks the dynamic surface three ways: the
// session's action listing holds none of the inventory's actions, which does
// not depend on how find ranks a query and is held to group.get as a positive
// control; find, asked for the inventory, lists none of them; and execute
// answers every one of the eight as an action the catalog does not have.
// Find and execute go through Raw: find is discovery, and each execute names
// an action the catalog does not have, so neither is a call the coverage
// report credits.
func assertCredentialActionUnknown(e *harness.Env, s *harness.Session) {
	e.T.Helper()

	listsGroupGet := false
	for _, action := range s.Actions() {
		if string(action) == groupGetAction {
			listsGroupGet = true
		}
		if strings.HasPrefix(string(action), credentialActionPrefix) {
			e.T.Errorf("the dynamic session serves the action %s on a self-managed instance, which answers its route with 404", action)
		}
	}
	if !listsGroupGet {
		e.T.Errorf("the dynamic session does not serve %s, so the absence of the inventory's actions says nothing", groupGetAction)
	}

	found, err := s.Raw(&mcp.CallToolParams{
		Name:      dynamictools.FindActionToolName,
		Arguments: dynamictools.FindInput{Query: "group credentials inventory personal access tokens ssh keys", Limit: 20},
	})
	if err != nil {
		e.T.Fatalf("%s: %v", dynamictools.FindActionToolName, err)
	}
	if found == nil || found.IsError {
		e.T.Fatalf("%s answered an error: %+v", dynamictools.FindActionToolName, found)
	}
	encoded, err := json.Marshal(found.StructuredContent)
	if err != nil {
		e.T.Fatalf("encoding the %s answer: %v", dynamictools.FindActionToolName, err)
	}
	var out dynamictools.FindOutput
	if err = json.Unmarshal(encoded, &out); err != nil {
		e.T.Fatalf("decoding the %s answer: %v", dynamictools.FindActionToolName, err)
	}
	for _, result := range out.Results {
		if strings.HasPrefix(result.ID, credentialActionPrefix) {
			e.T.Errorf("find lists %s on a self-managed instance, which answers its route with 404", result.ID)
		}
	}

	for _, route := range credentialRoutes {
		action := credentialActionPrefix + route
		executed, execErr := s.Raw(&mcp.CallToolParams{
			Name:      dynamictools.ExecuteActionToolName,
			Arguments: map[string]any{"action": action, "params": map[string]any{"group_id": "1"}},
		})
		if execErr != nil {
			e.T.Fatalf("executing %s: %v", action, execErr)
		}
		if executed == nil || !executed.IsError {
			e.T.Errorf("executing %s answered %+v, want a refusal", action, executed)
			continue
		}
		text := credentialResultText(executed)
		if !strings.Contains(text, "unknown action") {
			e.T.Errorf("executing %s answered %q, want the answer an action the catalog does not have gets", action, firstLine(text))
		}
		// The answer of an action the tier withholds names a tier to pin,
		// which no tier of a self-managed instance would serve.
		if strings.Contains(text, "is not available") {
			e.T.Errorf("executing %s answered %q, which names the action as withheld rather than absent", action, firstLine(text))
		}
	}
}

// credentialResultText joins the text blocks of a tool result.
func credentialResultText(result *mcp.CallToolResult) string {
	var b strings.Builder
	for _, content := range result.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}
