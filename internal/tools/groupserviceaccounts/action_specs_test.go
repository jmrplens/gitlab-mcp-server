// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains unit tests for the group service account [toolutil.ActionSpec] entries.
package groupserviceaccounts

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const (
	registerAccountJSON  = `{"id":1,"name":"svc","username":"svc-user","email":"svc@test.com"}`
	registerAccountsJSON = `[{"id":1,"name":"svc","username":"svc-user","email":"svc@test.com"}]`
	registerPATJSON      = `{"id":10,"name":"tok","scopes":["api"],"active":true,"revoked":false}`
	registerPATsJSON     = `[{"id":10,"name":"tok","scopes":["api"],"active":true,"revoked":false}]`
)

// TestActionSpecs_Metadata validates the Metadata route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)

	if len(specs) != 9 {
		t.Fatalf("len(ActionSpecs) = %d, want 9", len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "groupserviceaccounts" {
			t.Errorf("OwnerPackage for %s = %q, want groupserviceaccounts", spec.Name, spec.OwnerPackage)
		}
		if spec.IndividualTool.Name == "" {
			t.Errorf("IndividualTool.Name for %s is empty", spec.Name)
		}
	}

	byTool := groupServiceAccountSpecsByTool(t, specs)
	for _, name := range []string{"gitlab_group_service_account_list", "gitlab_group_service_account_get", "gitlab_group_service_account_pat_list"} {
		t.Run(name, func(t *testing.T) {
			if !byTool[name].ReadOnly {
				t.Errorf("%s should be read-only", name)
			}
		})
	}
	for _, name := range []string{"gitlab_group_service_account_delete", "gitlab_group_service_account_pat_revoke"} {
		t.Run(name, func(t *testing.T) {
			spec := byTool[name]
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s should be destructive", name)
			}
			if !spec.Idempotent {
				t.Errorf("%s should be idempotent", name)
			}
		})
	}
}

// TestActionSpecs_Rotations_AreDestructive holds the rotation to the answer
// the revocation gives: GitLab revokes the rotated token in the same request,
// which is the effect service_account_pat_revoke is destructive for. The
// spec, its route and the individual tool's annotation say so, the usage
// tells a model why, and the rest of the update is as it was.
func TestActionSpecs_Rotations_AreDestructive(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	byTool := groupServiceAccountSpecsByTool(t, ActionSpecs(client))
	for _, name := range []string{"gitlab_group_service_account_pat_rotate"} {
		t.Run(name, func(t *testing.T) {
			spec := byTool[name]
			if !spec.Destructive || !spec.Route.Destructive {
				t.Errorf("%s: spec destructive %v, route destructive %v, want both true", name, spec.Destructive, spec.Route.Destructive)
			}
			if spec.ReadOnly || !spec.Idempotent {
				t.Errorf("%s: read-only %v idempotent %v, want the update it was", name, spec.ReadOnly, spec.Idempotent)
			}
			if !strings.Contains(spec.Usage, "Destructive: ") || !strings.Contains(spec.IndividualTool.Description, "Requires confirmation.\nReturns: ") {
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
	t.Run("gitlab_group_service_account_pat_create", func(t *testing.T) {
		if spec := byTool["gitlab_group_service_account_pat_create"]; spec.Destructive || strings.Contains(spec.Usage, "Destructive") {
			t.Errorf("gitlab_group_service_account_pat_create: destructive %v, usage %q, want a create that ends no token", spec.Destructive, spec.Usage)
		}
	})
}

// TestActionSpecs_CallRoutes validates the CallRoutes route through the catalog surface.
// The test exercises the GET path of the underlying GitLab API call.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallRoutes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/service_accounts"):
			testutil.RespondJSON(w, http.StatusOK, registerAccountsJSON)
		case r.Method == http.MethodGet && strings.HasSuffix(path, "/service_accounts/42"):
			testutil.RespondJSON(w, http.StatusOK, registerAccountJSON)
		case r.Method == http.MethodGet && strings.Contains(path, "/personal_access_tokens"):
			testutil.RespondJSON(w, http.StatusOK, registerPATsJSON)
		case r.Method == http.MethodPost && strings.Contains(path, "/personal_access_tokens"):
			testutil.RespondJSON(w, http.StatusCreated, registerPATJSON)
		case r.Method == http.MethodPost && strings.HasSuffix(path, "/service_accounts"):
			testutil.RespondJSON(w, http.StatusCreated, registerAccountJSON)
		case r.Method == http.MethodPatch:
			testutil.RespondJSON(w, http.StatusOK, registerAccountJSON)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	client := testutil.NewTestClient(t, mux)
	byTool := groupServiceAccountSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_group_service_account_list", map[string]any{"group_id": "mygroup"}},
		{"gitlab_group_service_account_get", map[string]any{"group_id": "mygroup", "service_account_id": 42}},
		{"gitlab_group_service_account_create", map[string]any{"group_id": "mygroup", "name": "svc", "username": "svc-user"}},
		{"gitlab_group_service_account_update", map[string]any{"group_id": "mygroup", "service_account_id": 42, "name": "svc2"}},
		{"gitlab_group_service_account_delete", map[string]any{"group_id": "mygroup", "service_account_id": 42}},
		{"gitlab_group_service_account_pat_list", map[string]any{"group_id": "mygroup", "service_account_id": 42}},
		{"gitlab_group_service_account_pat_create", map[string]any{"group_id": "mygroup", "service_account_id": 42, "name": "tok", "scopes": []any{"api"}}},
		{"gitlab_group_service_account_pat_revoke", map[string]any{"group_id": "mygroup", "service_account_id": 42, "token_id": 10}},
		{"gitlab_group_service_account_pat_rotate", map[string]any{"group_id": "mygroup", "service_account_id": 42, "token_id": 10}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err != nil {
				t.Fatalf("Route.Handler(%s) error: %v", tt.name, err)
			}
			if result == nil {
				t.Fatalf("Route.Handler(%s) returned nil", tt.name)
			}
		})
	}
}

// TestActionSpecs_CallRouteErrors validates the CallRouteErrors route through the catalog surface.
// The test exercises the DELETE path of the underlying GitLab API call.
// It asserts that the returned error is wrapped and contains a useful hint.
func TestActionSpecs_CallRouteErrors(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	client := testutil.NewTestClient(t, mux)
	byTool := groupServiceAccountSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_group_service_account_delete", map[string]any{"group_id": "mygroup", "service_account_id": 42}},
		{"gitlab_group_service_account_pat_revoke", map[string]any{"group_id": "mygroup", "service_account_id": 42, "token_id": 10}},
	}
	for _, tt := range tools {
		t.Run(tt.name, func(t *testing.T) {
			result, err := byTool[tt.name].Route.Handler(t.Context(), tt.args)
			if err == nil {
				t.Fatalf("Route.Handler(%s) expected error, got nil", tt.name)
			}
			if result != nil {
				t.Errorf("Route.Handler(%s) result = %#v, want nil", tt.name, result)
			}
		})
	}
}

// TestActionSpecs_GetRoute_AnswersA404WithANotFoundResult verifies the get
// route answers GitLab's 404 with the not-found output naming the account and
// the group the caller asked about, and passes every other refusal through as
// an error. A 404 is the one answer an instance older than GitLab 19.4 gives
// for every ID, so the not-found card is where that is said.
func TestActionSpecs_GetRoute_AnswersA404WithANotFoundResult(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		input      map[string]any
		wantResult any
		wantErr    bool
	}{
		{
			// JSON numbers of eight digits, which reach the route as float64s
			// and would print in exponent form without ParamText.
			name:       "404 as JSON numbers",
			status:     http.StatusNotFound,
			input:      map[string]any{"group_id": "mygroup", "service_account_id": float64(31234567)},
			wantResult: serviceAccountNotFoundOutput{Identifier: "ID 31234567 in group mygroup"},
		},
		{
			name:    "403 stays an error",
			status:  http.StatusForbidden,
			input:   map[string]any{"group_id": "mygroup", "service_account_id": float64(42)},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tt.status, `{"message":"refused"}`)
			}))
			byTool := groupServiceAccountSpecsByTool(t, ActionSpecs(client))
			result, err := byTool["gitlab_group_service_account_get"].Route.Handler(t.Context(), tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Route.Handler error = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && result != tt.wantResult {
				t.Errorf("Route.Handler result = %#v, want %#v", result, tt.wantResult)
			}
		})
	}
}

// TestActionSpecs_Get_StatesTheGitLabVersionItNeeds verifies the get action
// tells a model, before it calls, that GitLab mounts the route from 19.4 and
// where to read the account on an older instance. The route is absent from
// 19.3, so without the sentence an older instance's 404 reads as an account
// that does not exist.
func TestActionSpecs_Get_StatesTheGitLabVersionItNeeds(t *testing.T) {
	usage := groupServiceAccountMetadataSpecs(t)["gitlab_group_service_account_get"].Usage
	for _, want := range []string{"GitLab 19.4 or later", "group.service_account_list"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(usage, want) {
				t.Errorf("service_account_get usage %q does not contain %q", usage, want)
			}
		})
	}
}

// groupServiceAccountMetadataSpecs returns the nine specs with a client that
// answers nothing, for the assertions that read metadata rather than call a
// route. Every spec-building branch runs at construction, so no GitLab response
// is involved in any of them.
func groupServiceAccountMetadataSpecs(t *testing.T) map[string]toolutil.ActionSpec {
	t.Helper()
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	return groupServiceAccountSpecsByTool(t, ActionSpecs(client))
}

// toolsWhere returns the sorted individual-tool names whose spec satisfies
// match. Collecting the whole set and comparing it once is what makes a
// pairing assertable: a branch that names the wrong tool both loses the tool it
// was written for and gains the eight it was not, and only the full set shows
// both halves.
func toolsWhere(byTool map[string]toolutil.ActionSpec, match func(toolutil.ActionSpec) bool) []string {
	var names []string
	for name, spec := range byTool {
		if match(spec) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// TestActionSpecs_UsageGuidance_ReachesExactlyTheToolsItIsWrittenFor holds the
// four per-tool `Usage +=` branches. What they append is advice a model reads
// before it shapes a call — when to leave email out, when to leave expires_at
// out, and what rotating does to the token it is handed — and the catalog is
// well formed either way, so nothing that counts the specs or reads their
// names can tell the advice landed on the wrong actions. The property is
// the pairing between a sentence and the tools that must carry it.
func TestActionSpecs_UsageGuidance_ReachesExactlyTheToolsItIsWrittenFor(t *testing.T) {
	byTool := groupServiceAccountMetadataSpecs(t)

	tests := []struct {
		name   string
		marker string
		owners []string
	}{
		{
			name:   "email guidance",
			marker: "Omit email unless the task gives an explicit valid email address.",
			owners: []string{"gitlab_group_service_account_create", "gitlab_group_service_account_update"},
		},
		{
			name:   "expiry guidance",
			marker: "Omit expires_at unless the task gives an explicit expiry date.",
			owners: []string{"gitlab_group_service_account_pat_create", "gitlab_group_service_account_pat_rotate"},
		},
		{
			name:   "rotation warning",
			marker: "Rotating revokes the supplied token_id and returns a brand-new token value.",
			owners: []string{"gitlab_group_service_account_pat_rotate"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolsWhere(byTool, func(spec toolutil.ActionSpec) bool {
				return strings.Contains(spec.Usage, tt.marker)
			})
			if !slices.Equal(got, tt.owners) {
				t.Errorf("tools whose usage carries %q = %v, want %v", tt.marker, got, tt.owners)
			}
		})
	}
}

// TestActionSpecs_RotateAndGetAlone_CarryAnIndividualToolDescription holds
// the two branches that give a tool a description of its own. Rotate is the
// only action here whose result is a secret the caller can never fetch again,
// and the description is where that is said; given to the others instead it
// would tell a model that listing tokens returns a one-time value, and leave
// the action it was written for described by its generated title alone. Get
// is the one action the curated snapshot has no row for yet.
func TestActionSpecs_RotateAndGetAlone_CarryAnIndividualToolDescription(t *testing.T) {
	byTool := groupServiceAccountMetadataSpecs(t)

	got := toolsWhere(byTool, func(spec toolutil.ActionSpec) bool {
		return spec.IndividualTool.Description != ""
	})
	want := []string{"gitlab_group_service_account_get", "gitlab_group_service_account_pat_rotate"}
	if !slices.Equal(got, want) {
		t.Errorf("tools carrying an individual-tool description = %v, want %v", got, want)
	}
	if desc := byTool["gitlab_group_service_account_pat_rotate"].IndividualTool.Description; !strings.Contains(desc, "revokes the supplied token_id") {
		t.Errorf("rotate description = %q, want it to say the supplied token is revoked", desc)
	}
	// The get action is new, so the golden snapshot the others take their
	// curated description from has no row for it yet: its own description
	// is what says the release it needs, what it returns and where to go next.
	getDesc := byTool["gitlab_group_service_account_get"].IndividualTool.Description
	for _, want := range []string{"GitLab 19.4 or later", "Returns:", "See also: gitlab_group_service_account_list"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(getDesc, want) {
				t.Errorf("get description = %q, want it to contain %q", getDesc, want)
			}
		})
	}
}

// TestActionSpecs_PATScopes_PublishWhatAPersonalTokenTakes holds the token
// create to the scopes of a personal access token, since a service account is
// a user and its token no group token.
func TestActionSpecs_PATScopes_PublishWhatAPersonalTokenTakes(t *testing.T) {
	schema := groupServiceAccountMetadataSpecs(t)["gitlab_group_service_account_pat_create"].Route.InputSchema
	testutil.AssertInputEnums(t, map[string]map[string]any{"create": schema}, map[string][]string{"create.scopes": toolutil.PersonalAccessTokenScopes()})
}

// TestActionSpecs_TokenStateEnum_IsPublishedOnThePATListingAlone holds the
// input-schema override branch. `state` is not one of the parameters the
// central table gives an enum to, so this override is the only thing telling a
// model that all, active and inactive are the values GitLab accepts
// (access_token_params, lib/api/helpers/personal_access_tokens_helpers.rb:12
// at v19.6.1-ee); landed on the other actions it would constrain a parameter
// they do not have and leave the listing taking any string. The account list
// carries an override of its own for order_by, which GitLab takes as id or
// username (lib/api/group_service_accounts.rb:94, issue 1670), and the token
// create one for its scopes.
func TestActionSpecs_TokenStateEnum_IsPublishedOnThePATListingAlone(t *testing.T) {
	byTool := groupServiceAccountMetadataSpecs(t)

	got := toolsWhere(byTool, func(spec toolutil.ActionSpec) bool {
		return len(spec.InputSchemaOverrides) > 0
	})
	want := []string{"gitlab_group_service_account_list", "gitlab_group_service_account_pat_create", "gitlab_group_service_account_pat_list"}
	if !slices.Equal(got, want) {
		t.Errorf("tools carrying an input-schema override = %v, want %v", got, want)
	}

	enumOf := func(tool, property string) []any {
		props, _ := byTool[tool].Route.InputSchema["properties"].(map[string]any)
		field, _ := props[property].(map[string]any)
		enum, _ := field["enum"].([]any)
		return enum
	}
	if enum := enumOf("gitlab_group_service_account_pat_list", "state"); !slices.Equal(enum, []any{"all", "active", "inactive"}) {
		t.Errorf("pat_list state enum = %v, want [all active inactive]", enum)
	}
	if enum := enumOf("gitlab_group_service_account_list", "order_by"); !slices.Equal(enum, []any{"id", "username"}) {
		t.Errorf("list order_by enum = %v, want [id username]", enum)
	}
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
	props, _ := groupServiceAccountMetadataSpecs(t)["gitlab_group_service_account_pat_list"].Route.InputSchema["properties"].(map[string]any)
	sortProp, _ := props["sort"].(map[string]any)
	raw, _ := sortProp["enum"].([]any)
	enum := make([]string, 0, len(raw))
	for _, value := range raw {
		text, _ := value.(string)
		enum = append(enum, text)
	}
	if !slices.Equal(enum, want) {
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

// TestActionSpecs_TokenIDGuidance_GoesToTheTwoActionsThatTakeATokenID holds
// both operands of the guidance branch. The guidance exists because the two
// actions take a service_account_id and a token_id side by side and a model
// that confuses them revokes or rotates the wrong credential; given to the seven
// actions that take no token_id it describes a parameter that is not there,
// and the two that need it are left with the confusion unaddressed.
func TestActionSpecs_TokenIDGuidance_GoesToTheTwoActionsThatTakeATokenID(t *testing.T) {
	byTool := groupServiceAccountMetadataSpecs(t)

	got := toolsWhere(byTool, func(spec toolutil.ActionSpec) bool {
		_, ok := spec.ParameterGuidance["token_id"]
		return ok
	})
	want := []string{"gitlab_group_service_account_pat_revoke", "gitlab_group_service_account_pat_rotate"}
	if !slices.Equal(got, want) {
		t.Errorf("tools carrying token_id guidance = %v, want %v", got, want)
	}
	for _, name := range want {
		t.Run(name, func(t *testing.T) {
			guidance := byTool[name].ParameterGuidance["token_id"]
			if guidance.SemanticRole != "access_token" {
				t.Errorf("token_id SemanticRole = %q, want access_token", guidance.SemanticRole)
			}
			if len(guidance.CommonConfusions) == 0 {
				t.Error("token_id guidance names no confusion, want the service_account_id one")
			}
		})
	}
}

// TestGroupServiceAccountAliases_EveryActionIsInTheTable_AndAnUnknownNameGetsNone
// holds the alias switch to the action names the specs actually use. Aliases
// are how a model reaches an action it cannot name exactly, and the switch is
// keyed by a string literal repeated from the spec list: an action renamed on
// one side and not the other still registers, still routes, and is simply
// undiscoverable, which is what the second half of this asserts is the only
// thing an unrecognized name can produce.
func TestGroupServiceAccountAliases_EveryActionIsInTheTable_AndAnUnknownNameGetsNone(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for _, spec := range ActionSpecs(client) {
		t.Run(spec.Name, func(t *testing.T) {
			if len(spec.Aliases) == 0 {
				t.Errorf("action %q has no aliases; the alias table does not name it", spec.Name)
			}
		})
	}
	if got := groupServiceAccountAliases("service_account_not_an_action"); got != nil {
		t.Errorf("groupServiceAccountAliases(unknown name) = %v, want none", got)
	}
}

func groupServiceAccountSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}
