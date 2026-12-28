// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// action_specs_test.go contains unit tests for the group wiki [toolutil.ActionSpec] entries.
package groupwikis

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// genericGroupWikiUsage is the placeholder Usage groupWikiOptions produces and
// decorateGroupWikiMeta is meant to replace. Naming it here is what lets a test
// assert the decoration ran against the exact value it had to move away from.
const genericGroupWikiUsage = "Use to execute groupwikis domain action."

// genericGroupWikiRelated returns the placeholder RelatedActions groupWikiOptions
// produces. It is a function rather than a package-level slice so no test can
// leave the next one comparing against a mutated copy.
func genericGroupWikiRelated() []string { return []string{"group.get"} }

const registerWikiJSON = `{
	"format": "markdown",
	"slug": "home",
	"title": "Home",
	"content": "# Welcome",
	"encoding": "UTF-8"
}`

// TestActionSpecs_RoleTexts_NameThePlannerRole holds the delete usage and the
// internal note texts to GitLab's role files: a Planner deletes group wiki
// pages, as a Developer does and a Reporter does not, and reads internal notes.
func TestActionSpecs_RoleTexts_NameThePlannerRole(t *testing.T) {
	byTool := groupWikiSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))
	noteCreate := byTool["gitlab_group_wiki_note_create"]
	properties, _ := noteCreate.Route.InputSchema["properties"].(map[string]any)
	internal, _ := properties["internal"].(map[string]any)
	internalText, _ := internal["description"].(string)

	tests := []struct{ name, text, want string }{
		{"delete usage", byTool["gitlab_group_wiki_delete"].Usage, "Requires the Planner role, or the Developer role or higher"},
		{"internal note usage", noteCreate.Usage, "at least the Planner role"},
		{"internal note parameter", internalText, "at least the Planner role"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !strings.Contains(tt.text, tt.want) {
				t.Errorf("text = %q, want it to say %q", tt.text, tt.want)
			}
		})
	}
}

// TestActionSpecs_Metadata validates the classification the catalog publishes
// for each group wiki action: the owner package, an individual tool name on
// every one, the two reads marked read-only, and the delete marked destructive
// and idempotent. It makes no GitLab call; the mock is there to build a client.
func TestActionSpecs_Metadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	specs := ActionSpecs(client)

	if len(specs) != 11 {
		t.Fatalf("len(ActionSpecs) = %d, want 11", len(specs))
	}
	for _, spec := range specs {
		if spec.OwnerPackage != "groupwikis" {
			t.Errorf("OwnerPackage for %s = %q, want groupwikis", spec.Name, spec.OwnerPackage)
		}
		if spec.IndividualTool.Name == "" {
			t.Errorf("IndividualTool.Name for %s is empty", spec.Name)
		}
	}

	byTool := groupWikiSpecsByTool(t, specs)
	for _, name := range []string{"gitlab_group_wiki_list", "gitlab_group_wiki_get"} {
		t.Run(name, func(t *testing.T) {
			if !byTool[name].ReadOnly {
				t.Errorf("%s should be read-only", name)
			}
		})
	}
	spec := byTool["gitlab_group_wiki_delete"]
	if !spec.Destructive || !spec.Route.Destructive {
		t.Error("delete action should be destructive")
	}
	if !spec.Idempotent {
		t.Error("delete action should be idempotent")
	}
}

// TestActionSpecs_CallRoutes validates the CallRoutes route through the catalog surface.
// The mock GitLab API at /api/v4/groups/42/wikis (GET) responds with HTTP OK.
// It asserts the route returns the expected error or result.
func TestActionSpecs_CallRoutes(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/wikis":
			testutil.RespondJSON(w, http.StatusOK, `[`+registerWikiJSON+`]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v4/groups/42/wikis/home":
			testutil.RespondJSON(w, http.StatusOK, registerWikiJSON)
		case r.Method == http.MethodPost:
			testutil.RespondJSON(w, http.StatusCreated, registerWikiJSON)
		case r.Method == http.MethodPut:
			testutil.RespondJSON(w, http.StatusOK, registerWikiJSON)
		case r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	})
	client := testutil.NewTestClient(t, mux)
	byTool := groupWikiSpecsByTool(t, ActionSpecs(client))

	tools := []struct {
		name string
		args map[string]any
	}{
		{"gitlab_group_wiki_list", map[string]any{"group_id": "42"}},
		{"gitlab_group_wiki_get", map[string]any{"group_id": "42", "slug": "home"}},
		{"gitlab_group_wiki_create", map[string]any{"group_id": "42", "title": "Home", "content": "# Welcome"}},
		{"gitlab_group_wiki_edit", map[string]any{"group_id": "42", "slug": "home", "content": "# Updated"}},
		{"gitlab_group_wiki_delete", map[string]any{"group_id": "42", "slug": "home"}},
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

// TestActionSpecs_CallRouteError validates that a refused DELETE reaches the
// caller as an error through the catalog route rather than as a nil result the
// dispatcher would publish as success. It asserts that an error comes back and
// that no result comes back with it, and nothing about what the error says: the
// operation label and the hint are held by
// TestGroupWikis_RefusalsCarryTheirOwnOperationAndHint.
func TestActionSpecs_CallRouteError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			testutil.RespondJSON(w, http.StatusForbidden, `{"message":"server error"}`)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	client := testutil.NewTestClient(t, mux)
	spec := groupWikiSpecsByTool(t, ActionSpecs(client))["gitlab_group_wiki_delete"]

	result, err := spec.Route.Handler(t.Context(), map[string]any{"group_id": "42", "slug": "home"})
	if err == nil {
		t.Fatal("Route.Handler expected error, got nil")
	}
	if result != nil {
		t.Errorf("Route.Handler result = %#v, want nil", result)
	}
}

// groupWikiDiscovery is what one group wiki tool must be discoverable by: the
// natural-language phrases a model's own words are matched against, and the
// actions it is pointed at next.
type groupWikiDiscovery struct {
	aliases []string
	related []string
}

// groupWikiDiscoveryWant spells out that metadata per tool, as literals rather
// than as a read of groupWikiActionMeta. The comparison used to take its
// expectation from the very table it was judging, so two entries could trade
// places whole and pass: gitlab_group_wiki_delete would be the tool found under
// "create group wiki page", and a model asking to add a page would be offered
// the one that removes it. No committed artifact carries aliases, so nothing
// tree-wide holds them either; this table is the only place the phrases and the
// tool that publishes them are written down together.
var groupWikiDiscoveryWant = map[string]groupWikiDiscovery{
	"gitlab_group_wiki_list": {
		aliases: []string{"list group wiki pages", "show group wiki", "find group wiki pages"},
		related: []string{"group.wiki_get", "group.wiki_create", "group.get"},
	},
	"gitlab_group_wiki_get": {
		aliases: []string{"get group wiki page", "read group wiki page", "show group wiki page content"},
		related: []string{"group.wiki_list", "group.wiki_edit", "group.wiki_delete"},
	},
	"gitlab_group_wiki_create": {
		aliases: []string{"create group wiki page", "add group wiki page", "new group wiki page"},
		related: []string{"group.wiki_list", "group.wiki_get", "group.wiki_edit"},
	},
	"gitlab_group_wiki_edit": {
		aliases: []string{"edit group wiki page", "update group wiki page", "rename group wiki page"},
		related: []string{"group.wiki_get", "group.wiki_list", "group.wiki_delete"},
	},
	"gitlab_group_wiki_delete": {
		aliases: []string{"delete group wiki page", "remove group wiki page", "destroy group wiki page", "drop group wiki page"},
		related: []string{"group.wiki_get", "group.wiki_list", "group.wiki_edit"},
	},
}

// assertGroupWikiSpecMetadata checks one spec for the rich metadata every
// group wiki tool must carry: a specific Usage, group-specific natural
// language aliases, related actions, and the Returns/See also description.
func assertGroupWikiSpecMetadata(t *testing.T, name string, spec toolutil.ActionSpec) {
	t.Helper()
	want, ok := groupWikiDiscoveryWant[name]
	if !ok {
		t.Fatalf("%s: no expected discovery metadata is written for this tool", name)
	}
	if spec.Usage == "" || spec.Usage == genericGroupWikiUsage {
		t.Errorf("%s: generic or empty Usage: %q", name, spec.Usage)
	}
	if len(spec.Aliases) == 0 || spec.Aliases[0] == name {
		t.Errorf("%s: aliases not replaced with natural-language phrases: %v", name, spec.Aliases)
	}
	if !slices.Equal(spec.Aliases, want.aliases) {
		t.Errorf("%s: Aliases = %v, want %v", name, spec.Aliases, want.aliases)
	}
	for _, alias := range spec.Aliases {
		if !containsSubstr(alias, "group") {
			t.Errorf("%s: alias %q is not group-wiki-specific", name, alias)
		}
	}
	// This tool's own related actions, not merely a non-empty list: the generic
	// options already carry one placeholder ("group.get"), so a length check
	// passes just as well when the decoration never ran and the model is left
	// with the placeholder as the only action this tool leads to.
	if !slices.Equal(spec.RelatedActions, want.related) {
		t.Errorf("%s: RelatedActions = %v, want %v", name, spec.RelatedActions, want.related)
	}
	if slices.Equal(spec.RelatedActions, genericGroupWikiRelated()) {
		t.Errorf("%s: RelatedActions still the generic placeholder: %v", name, spec.RelatedActions)
	}
	desc := spec.IndividualTool.Description
	if !containsSubstr(desc, "Returns:") || !containsSubstr(desc, "See also:") {
		t.Errorf("%s: description missing Returns:/See also: form: %q", name, desc)
	}
}

// TestActionSpecs_RichMetadata verifies that every group wiki action carries
// non-generic discovery metadata (Usage, Aliases, RelatedActions) and a
// "Returns: … See also: …" individual-tool description (1:1 audit R-META), that
// the natural-language aliases are group-wiki-specific (distinct from the
// project wikis package), and that decorateGroupWikiMeta is a no-op for an
// unknown tool. The doc comment sat above assertGroupWikiSpecMetadata, which
// left this test undocumented and that helper described as something else.
func TestActionSpecs_RichMetadata(t *testing.T) {
	client := testutil.NewTestClient(t, http.NewServeMux())
	byTool := groupWikiSpecsByTool(t, ActionSpecs(client))

	wantTools := []string{
		"gitlab_group_wiki_list",
		"gitlab_group_wiki_get",
		"gitlab_group_wiki_create",
		"gitlab_group_wiki_edit",
		"gitlab_group_wiki_delete",
	}
	for _, name := range wantTools {
		t.Run(name, func(t *testing.T) {
			spec, ok := byTool[name]
			if !ok {
				t.Fatalf("missing spec for %s", name)
			}
			assertGroupWikiSpecMetadata(t, name, spec)
		})
	}

	// decorateGroupWikiMeta must be a no-op for a tool with no metadata entry.
	opts := groupWikiOptions("gitlab_group_wiki_unknown")
	decorateGroupWikiMeta(&opts, "gitlab_group_wiki_unknown")
	if opts.Usage != genericGroupWikiUsage {
		t.Errorf("unknown tool Usage mutated: %q", opts.Usage)
	}
	if opts.IndividualTool.Description != "" {
		t.Errorf("unknown tool Description mutated: %q", opts.IndividualTool.Description)
	}
}

// TestActionSpecs_EditDescriptions_WarnOfWhatGitLabChangesUnasked verifies
// that the edit says GitLab takes markdown for a format left out, which
// converts an rdoc, asciidoc or org page whatever else the call changes, and
// that an empty content beside front_matter keeps the body.
func TestActionSpecs_EditDescriptions_WarnOfWhatGitLabChangesUnasked(t *testing.T) {
	spec := groupWikiSpecsByTool(t, ActionSpecs(testutil.NewTestClient(t, http.NewServeMux())))["gitlab_group_wiki_edit"]
	properties, _ := spec.Route.InputSchema["properties"].(map[string]any)
	for name, want := range map[string]string{
		"format":       "GitLab takes markdown when it is left out, so an update of an rdoc, asciidoc or org page that does not send its format converts the page to Markdown",
		"front_matter": "Send the page's own format with it when it is not markdown",
		"content":      "Sent with front_matter, an empty string keeps the body the page has",
	} {
		t.Run(name, func(t *testing.T) {
			property, _ := properties[name].(map[string]any)
			if description, _ := property["description"].(string); !containsSubstr(description, want) {
				t.Errorf("%s description = %q, want it to say %q", name, description, want)
			}
		})
	}
	if want := "send the page's own format with any change"; !containsSubstr(spec.Usage, want) {
		t.Errorf("Usage = %q, want it to say %q", spec.Usage, want)
	}
}

// TestDecorateGroupWikiMeta_EntryFillsNothing_KeepsEveryGenericDefault asserts
// that decorateGroupWikiMeta replaces exactly the fields its entry fills and
// leaves the rest as groupWikiOptions produced them. Every entry in the table
// today fills all four, so each of the four guards is a claim nothing exercises:
// were one dropped or inverted, an entry added later to override only its usage
// would silently blank the tool's aliases, and a tool discoverable under no
// alias is one a model asking in natural language never finds. The entry is
// inserted into the real map rather than passed to a helper, so what is asserted
// is the lookup and the decoration a spec actually goes through.
func TestDecorateGroupWikiMeta_EntryFillsNothing_KeepsEveryGenericDefault(t *testing.T) {
	const tool = "gitlab_group_wiki_partial"
	groupWikiActionMeta[tool] = groupWikiActionMetaEntry{}
	t.Cleanup(func() { delete(groupWikiActionMeta, tool) })

	opts := groupWikiOptions(tool)
	decorateGroupWikiMeta(&opts, tool)

	if opts.Usage != genericGroupWikiUsage {
		t.Errorf("Usage = %q, want the generic %q", opts.Usage, genericGroupWikiUsage)
	}
	if !slices.Equal(opts.Aliases, []string{tool}) {
		t.Errorf("Aliases = %#v, want the generic %#v", opts.Aliases, []string{tool})
	}
	if !slices.Equal(opts.RelatedActions, genericGroupWikiRelated()) {
		t.Errorf("RelatedActions = %#v, want the generic %#v", opts.RelatedActions, genericGroupWikiRelated())
	}
	if opts.IndividualTool.Description != "" {
		t.Errorf("Description = %q, want it left empty", opts.IndividualTool.Description)
	}
}

func containsSubstr(s, substr string) bool {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

func groupWikiSpecsByTool(t *testing.T, specs []toolutil.ActionSpec) map[string]toolutil.ActionSpec {
	t.Helper()
	byTool := make(map[string]toolutil.ActionSpec, len(specs))
	for _, spec := range specs {
		byTool[spec.IndividualTool.Name] = spec
	}
	return byTool
}
