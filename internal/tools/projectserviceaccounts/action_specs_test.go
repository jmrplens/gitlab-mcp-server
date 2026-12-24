// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains tests for the projectServiceAccountDescription function.
package projectserviceaccounts

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestProjectServiceAccountDescription_DefaultBranch verifies that
// projectServiceAccountDescription returns the generic fallback description
// when called with an unknown or empty action name.
func TestProjectServiceAccountDescription_DefaultBranch(t *testing.T) {
	for _, actionName := range []string{"", "unknown_action", "service_account_foo"} {
		t.Run(actionName, func(t *testing.T) {
			desc := projectServiceAccountDescription(actionName)
			if !strings.Contains(desc, "Manage GitLab project service accounts") {
				t.Errorf("expected fallback description for action %q, got %q", actionName, desc)
			}
		})
	}
}

// TestProjectServiceAccountAliases_UnknownAction_HasNone verifies the alias
// switch answers a name it does not know with no aliases at all. Every case of
// that switch is otherwise reached only by the one name it matches, so its last
// case is never once evaluated against anything else and a case that stopped
// being reachable would look exactly the same.
func TestProjectServiceAccountAliases_UnknownAction_HasNone(t *testing.T) {
	for _, actionName := range []string{"", "unknown_action", "service_account_foo"} {
		t.Run(actionName, func(t *testing.T) {
			if aliases := projectServiceAccountAliases(actionName); len(aliases) != 0 {
				t.Errorf("projectServiceAccountAliases(%q) = %v, want none", actionName, aliases)
			}
		})
	}
}

// TestActionSpecs_Rotations_AreDestructive holds the rotation to the answer
// the revocation gives: GitLab revokes the rotated token in the same request,
// which is the effect service_account_pat_revoke is destructive for. The
// spec, its route and the individual tool's annotation say so, the usage
// tells a model why, and the action stays the non-idempotent create it was,
// since a rotation repeated issues another token.
func TestActionSpecs_Rotations_AreDestructive(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	byName := make(map[string]toolutil.ActionSpec)
	for _, spec := range ActionSpecs(client) {
		byName[spec.Name] = spec
	}
	for _, name := range []string{"service_account_pat_rotate"} {
		t.Run(name, func(t *testing.T) {
			spec := byName[name]
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s: spec destructive %v, route destructive %v, want both true", name, spec.Destructive, spec.Route.Destructive)
			}
			if spec.ReadOnly || spec.Idempotent {
				t.Errorf("%s: read-only %v idempotent %v, want neither", name, spec.ReadOnly, spec.Idempotent)
			}
			if !strings.Contains(spec.Usage, "Destructive: ") || !strings.Contains(spec.IndividualTool.Description, "Requires confirmation. Returns: ") {
				t.Errorf("%s: usage %q and description %q do not both say the action asks", name, spec.Usage, spec.IndividualTool.Description)
			}
			tool, err := toolutil.IndividualToolFromActionSpec(spec, toolutil.IndividualToolProjectionOptions{})
			if err != nil {
				t.Fatalf("IndividualToolFromActionSpec() error = %v", err)
			}
			if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || !*tool.Annotations.DestructiveHint {
				t.Errorf("%s: destructiveHint is not true: %+v", name, tool.Annotations)
			}
		})
	}
	t.Run("service_account_pat_create", func(t *testing.T) {
		if spec := byName["service_account_pat_create"]; spec.Destructive || strings.Contains(spec.Usage, "Destructive") {
			t.Errorf("service_account_pat_create: destructive %v, usage %q, want a create that ends no token", spec.Destructive, spec.Usage)
		}
	})
}

// TestActionSpecs_ConditionalMetadataReachesOnlyTheActionsThatNeedIt holds each
// of the five per-action additions to exactly the actions it is written for:
// the token_id guidance on the two that take one, the email caution on the two
// that accept an email, the state enum on the one list that filters by it, the
// order_by enum on the account list, whose route orders by id or username
// (lib/api/project_service_accounts.rb:92 at v19.6.1-ee, issue 1670), the
// expiry caution on the two that set one, and the GitLab version note on the
// one action whose route GitLab mounts only from 19.4. Each is a name compared with a
// literal, so a misspelling attaches the advice to the wrong action in silence,
// and advice about a parameter an action does not have costs a model the call
// it builds from it.
func TestActionSpecs_ConditionalMetadataReachesOnlyTheActionsThatNeedIt(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	byName := make(map[string]toolutil.ActionSpec)
	for _, spec := range ActionSpecs(client) {
		byName[spec.Name] = spec
	}

	for _, tt := range []struct {
		name          string
		tokenGuidance bool
		emailCaution  bool
		expiryCaution bool
		versionNote   bool
		stateEnum     string
		orderByEnum   string
	}{
		{name: "service_account_list", orderByEnum: "id,username"},
		{name: "service_account_get", versionNote: true},
		{name: "service_account_create", emailCaution: true},
		{name: "service_account_update", emailCaution: true},
		{name: "service_account_delete"},
		{name: "service_account_pat_list", stateEnum: "all,active,inactive"},
		{name: "service_account_pat_create", expiryCaution: true},
		{name: "service_account_pat_rotate", tokenGuidance: true, expiryCaution: true},
		{name: "service_account_pat_revoke", tokenGuidance: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			spec, ok := byName[tt.name]
			if !ok {
				t.Fatalf("ActionSpecs has no %s", tt.name)
			}
			if _, has := spec.ParameterGuidance["token_id"]; has != tt.tokenGuidance {
				t.Errorf("token_id guidance = %v, want %v", has, tt.tokenGuidance)
			}
			if has := strings.Contains(spec.Usage, "Omit email"); has != tt.emailCaution {
				t.Errorf("email caution = %v, want %v", has, tt.emailCaution)
			}
			if has := strings.Contains(spec.Usage, "Omit expires_at"); has != tt.expiryCaution {
				t.Errorf("expires_at caution = %v, want %v", has, tt.expiryCaution)
			}
			if has := strings.Contains(spec.Usage, "Needs GitLab 19.4 or later"); has != tt.versionNote {
				t.Errorf("GitLab version note = %v, want %v", has, tt.versionNote)
			}
			if got := strings.Join(schemaEnumValues(spec, "state"), ","); got != tt.stateEnum {
				t.Errorf("state enum = %q, want %q", got, tt.stateEnum)
			}
			if got := strings.Join(schemaEnumValues(spec, "order_by"), ","); got != tt.orderByEnum {
				t.Errorf("order_by enum = %q, want %q", got, tt.orderByEnum)
			}
		})
	}
}

// TestActionSpecs_PATScopes_PublishWhatAPersonalTokenTakes holds the token
// create to the scopes of a personal access token, since a service account is
// a user and its token no project token.
func TestActionSpecs_PATScopes_PublishWhatAPersonalTokenTakes(t *testing.T) {
	schemas := map[string]map[string]any{}
	for _, spec := range ActionSpecs(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))) {
		schemas[spec.Name] = spec.Route.InputSchema
	}
	testutil.AssertInputEnums(t, schemas, map[string][]string{"service_account_pat_create.scopes": toolutil.PersonalAccessTokenScopes()})
}

// TestActionSpecs_TokenSortEnum_NamesTheEightDocumentedOrders verifies that
// the token list publishes sort as the eight named orders the route documents
// (access_token_params in lib/api/helpers/personal_access_tokens_helpers.rb at
// v19.5.0-ee), in its enum and in its description, rather than the asc and
// desc the catalog gives every sort parameter. PersonalAccessTokensFinder
// sorts only by a key of PersonalAccessToken.simple_sorts, which holds the
// eight documented orders and nine undocumented ones it inherits from
// Sortable, and leaves the tokens unsorted otherwise; asc and desc are not
// keys, so with them the schema admitted only two values GitLab ignores and
// refused every order it applies.
func TestActionSpecs_TokenSortEnum_NamesTheEightDocumentedOrders(t *testing.T) {
	want := []string{"created_asc", "created_desc", "expires_asc", "expires_desc", "last_used_asc", "last_used_desc", "name_asc", "name_desc"}
	client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
	var props map[string]any
	for _, spec := range ActionSpecs(client) {
		if spec.Name == "service_account_pat_list" {
			props, _ = spec.Route.InputSchema["properties"].(map[string]any)
		}
	}
	sortProp, _ := props["sort"].(map[string]any)
	raw, _ := sortProp["enum"].([]any)
	enum := make([]string, 0, len(raw))
	for _, value := range raw {
		text, _ := value.(string)
		enum = append(enum, text)
	}
	if strings.Join(enum, ",") != strings.Join(want, ",") {
		t.Errorf("pat_list sort enum = %v, want %v", enum, want)
	}
	desc, _ := sortProp["description"].(string)
	for _, value := range want {
		t.Run(value, func(t *testing.T) {
			if !strings.Contains(desc, value) {
				t.Errorf("pat_list sort description = %q, want it to name %s", desc, value)
			}
		})
	}
}

// schemaEnumValues reads back the enum an input-schema override publishes for
// one property, so a test can state which values it names rather than only that
// an override is present.
func schemaEnumValues(spec toolutil.ActionSpec, property string) []string {
	for _, override := range spec.InputSchemaOverrides {
		if override.PropertyPath != property {
			continue
		}
		raw, _ := override.Values["enum"].([]any)
		values := make([]string, 0, len(raw))
		for _, value := range raw {
			text, _ := value.(string)
			values = append(values, text)
		}
		return values
	}
	return nil
}
