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
// The actions are named by literal rather than by typed action IDs on
// purpose, as orbit_test.go names the Orbit group: they are absent from the
// catalog a self-managed instance builds, and a constant naming one would be
// refused by the static gate as not a catalog action, which is the very fact
// under test.

package ee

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

// TestGroupCredentials_SelfManaged_ServesNoInventoryAction asks the binary
// on every surface whether it serves the credentials inventory, and checks
// that it does not: the individual surface registers none of its eight
// tools, the meta surface's gitlab_group carries none of its routes, and on
// the dynamic surface find lists none of its actions and execute answers one
// as an action the catalog does not have.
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
// inventory's tools.
func assertNoCredentialTool(e *harness.Env, s *harness.Session) {
	e.T.Helper()
	served := map[string]bool{}
	for _, tool := range s.Tools() {
		served[tool] = true
	}
	for _, tool := range credentialIndividualTools {
		if served[tool] {
			e.T.Errorf("the individual session serves %s on a self-managed instance, which answers its route with 404", tool)
		}
	}
}

// assertNoCredentialRoute checks the definition gitlab_group is listed with,
// its description and its input schema, for a route of the inventory.
func assertNoCredentialRoute(e *harness.Env, s *harness.Session) {
	e.T.Helper()
	routes := []string{"list_pats", "list_ssh_keys", "revoke_pat", "delete_ssh_key", "list_resource_tokens", "revoke_resource_token", "rotate_resource_token", "rotate_pat"}
	for _, tool := range s.ToolDefinitions() {
		if tool.Name != metaGroupTool {
			continue
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil {
			e.T.Fatalf("encoding the %s input schema: %v", metaGroupTool, err)
		}
		for _, text := range []string{tool.Description, string(schema)} {
			for _, route := range routes {
				if strings.Contains(text, credentialRoutePrefix+route) {
					e.T.Errorf("the meta session's %s offers the route %s on a self-managed instance", metaGroupTool, credentialRoutePrefix+route)
				}
			}
		}
		return
	}
	e.T.Errorf("the meta session does not serve %s, so the absence of the inventory's routes says nothing", metaGroupTool)
}

// assertCredentialActionUnknown asks find for the inventory and execute for
// one of its actions on the dynamic surface. Both go through Raw: find is
// discovery, and the execute names an action the catalog does not have, so
// neither is a call the coverage report credits.
func assertCredentialActionUnknown(e *harness.Env, s *harness.Session) {
	e.T.Helper()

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

	action := credentialActionPrefix + "list_pats"
	executed, err := s.Raw(&mcp.CallToolParams{
		Name:      dynamictools.ExecuteActionToolName,
		Arguments: map[string]any{"action": action, "params": map[string]any{"group_id": "1"}},
	})
	if err != nil {
		e.T.Fatalf("executing %s: %v", action, err)
	}
	if executed == nil || !executed.IsError {
		e.T.Fatalf("executing %s answered %+v, want a refusal", action, executed)
	}
	text := credentialResultText(executed)
	if !strings.Contains(text, "unknown action") {
		e.T.Errorf("executing %s answered %q, want the answer an action the catalog does not have gets", action, firstLine(text))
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
