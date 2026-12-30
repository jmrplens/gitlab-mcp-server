// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"slices"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

func TestProperties_SchemaShapes_ReturnTheObjectOrNil(t *testing.T) {
	props := map[string]any{"a": map[string]any{}}
	if got := properties(map[string]any{"properties": props}); len(got) != 1 {
		t.Errorf("properties() = %v, want the properties object", got)
	}
	if got := properties(map[string]any{"properties": "x"}); got != nil {
		t.Errorf("properties() of a non-object = %v, want nil", got)
	}
	if got := properties(nil); got != nil {
		t.Errorf("properties(nil) = %v, want nil", got)
	}
}

func TestStringList_EveryEncoding_ReadsTheNames(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  []string
	}{
		{name: "reflected", value: []string{"a", "b"}, want: []string{"a", "b"}},
		{name: "decoded", value: []any{"a", "b"}, want: []string{"a", "b"}},
		{name: "absent", value: nil, want: []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stringList(tt.value); !slices.Equal(got, tt.want) {
				t.Errorf("stringList() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestSchemaType_EverySchemaShape_RendersItsType(t *testing.T) {
	tests := []struct {
		name     string
		property map[string]any
		want     string
	}{
		{name: "plain", property: map[string]any{"type": "string"}, want: "`string`"},
		{name: "nullable", property: map[string]any{"type": []any{"null", "boolean"}}, want: "`boolean`"},
		{name: "union", property: map[string]any{"type": []any{"string", "integer"}}, want: "`string/integer`"},
		{name: "one of", property: map[string]any{"oneOf": []any{map[string]any{"type": "boolean"}, map[string]any{"type": "string"}}}, want: "`boolean/string`"},
		{name: "any of", property: map[string]any{"anyOf": []any{map[string]any{"type": "integer"}}}, want: "`integer`"},
		{name: "untyped", property: map[string]any{}, want: "`any`"},
		{name: "array", property: map[string]any{"type": []any{"null", "array"}, "items": map[string]any{"type": "integer"}}, want: "`integer[]`"},
		{name: "array of untyped", property: map[string]any{"type": "array"}, want: "`any[]`"},
		{name: "enum", property: map[string]any{"type": "string", "enum": []any{"asc", "desc"}}, want: "`string` (`asc`, `desc`)"},
		{name: "enum with the empty string", property: map[string]any{"type": "string", "enum": []any{"onTrack", ""}}, want: "`string` (`onTrack`, `\"\"`)"},
		{name: "array enum", property: map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []any{"a"}}}, want: "`string[]` (`a`)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := schemaType(tt.property, nil); got != tt.want {
				t.Errorf("schemaType() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestParameters_AValueNotEveryInstanceTakes_CarriesWhatItNeeds verifies that a
// value of a closed list is marked with the tier or the build it asks for, of a
// text, a number and a list alike, and that one the parameter's own tier or
// build already implies is not, since every reader who has the parameter has
// that value.
func TestParameters_AValueNotEveryInstanceTakes_CarriesWhatItNeeds(t *testing.T) {
	for _, tc := range []struct {
		name     string
		property map[string]any
		tier     edition.Tier
		asked    string
		needs    map[string]string
		want     string
		marked   bool
	}{
		{
			name: "a text", property: map[string]any{"type": "string", "enum": []any{"asc", "weight", "health"}},
			needs: map[string]string{"p=weight": "premium", "p=health": "ultimate"}, want: "`string` (`asc`, `weight` (Premium), `health` (Ultimate))", marked: true,
		},
		{
			name: "a number", property: map[string]any{"type": "integer", "enum": []any{5, float64(10)}},
			needs: map[string]string{"p=5": "premium"}, want: "`integer` (`5` (Premium), `10`)", marked: true,
		},
		{
			name: "of a list, by the build", property: map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": []any{"a", "b"}}},
			needs: map[string]string{"p[]=b": toolutil.NeedsEnterpriseBuild}, want: "`string[]` (`a`, `b` (Enterprise Edition))", marked: true,
		},
		{
			name: "implied by the tier of the parameter", property: map[string]any{"type": "string", "enum": []any{"weight"}}, tier: edition.Premium,
			needs: map[string]string{"p=weight": "premium"}, want: "`string` (`weight`)",
		},
		{
			name: "implied by the build of the parameter", property: map[string]any{"type": "string", "enum": []any{"b"}}, asked: toolutil.NeedsEnterpriseBuild,
			needs: map[string]string{"p=b": toolutil.NeedsEnterpriseBuild}, want: "`string` (`b`)",
		},
		{
			name: "by registration features and by GitLab.com", property: map[string]any{"type": "string", "enum": []any{"github", "advanced", "workday", "google"}},
			needs: map[string]string{
				"p=github": toolutil.NeedsRegistrationFeatures, "p=advanced": toolutil.NeedsInstanceRegistrationFeatures,
				"p=workday": toolutil.NeedsGitLabDotComUltimate, "p=google": toolutil.NeedsGitLabDotCom,
			},
			want:   "`string` (`github` (Premium, Registration Features), `advanced` (Premium, Registration Features), `workday` (Ultimate, GitLab.com), `google` (GitLab.com))",
			marked: true,
		},
		{
			name: "of another parameter", property: map[string]any{"type": "string", "enum": []any{"weight"}},
			needs: map[string]string{"q=weight": "premium", "p.weight": "premium"}, want: "`string` (`weight`)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schema := map[string]any{"properties": map[string]any{"p": tc.property}}
			params, _, _ := parameters(schema, map[string]edition.Tier{"p": tc.tier}, map[string]string{"p": tc.asked}, tc.needs)
			if len(params) != 1 || params[0].typ != tc.want || (len(params[0].valueNeeds) > 0) != tc.marked {
				t.Errorf("parameters() = %+v, want %s, marked %t", params, tc.want, tc.marked)
			}
		})
	}
}

func TestParameters_Schema_RequiredFirstThenByName(t *testing.T) {
	schema := map[string]any{
		"properties": map[string]any{
			"zeta":  map[string]any{"type": "string", "description": "Zeta,required"},
			"alpha": map[string]any{"type": "string", "description": "Alpha"},
			"mid":   map[string]any{"type": "string"},
			"beta":  map[string]any{"type": "string"},
		},
		"required": []any{"zeta", "mid"},
		"anyOf":    []any{map[string]any{"required": []any{"alpha"}}, map[string]any{"required": []any{"beta", "zeta"}}},
	}
	params, oneOf, _ := parameters(schema, map[string]edition.Tier{"beta": edition.Premium}, nil, nil)
	var order []string
	for _, p := range params {
		order = append(order, p.name)
	}
	if !slices.Equal(order, []string{"mid", "zeta", "alpha", "beta"}) {
		t.Errorf("parameter order = %v, want the required ones first, each run by name", order)
	}
	if params[1].description != "Zeta" || !params[1].required || params[2].required {
		t.Errorf("zeta = %+v, alpha = %+v", params[1], params[2])
	}
	if params[3].tier != edition.Premium || params[0].tier != edition.Free {
		t.Errorf("tiers = %v, %v", params[3].tier, params[0].tier)
	}
	// zeta is required by the root list, so the second set is what that
	// branch adds to it: the page says what a call needs beyond the
	// required parameters, as find and gitlab://tools do.
	if !slices.EqualFunc(oneOf, [][]string{{"alpha"}, {"beta"}}, slices.Equal[[]string]) {
		t.Errorf("oneOf = %v, want [[alpha] [beta]]", oneOf)
	}
}

// TestParameters_Alternatives_ReadAsFindAndTheManifestReadThem verifies that
// the page states an action's alternatives through actioncatalog, the reading
// gitlab_find_action and gitlab://tools publish: a root oneOf is read as well
// as an anyOf, a keyword with a branch every call already satisfies asks for
// nothing, so the page does not say a call needs one of its other branches,
// and the alternatives of a oneOf alone are exclusive, as find and the
// manifest say, while those of an anyOf are not.
func TestParameters_Alternatives_ReadAsFindAndTheManifestReadThem(t *testing.T) {
	tests := []struct {
		name          string
		schema        map[string]any
		want          [][]string
		wantExclusive bool
	}{
		{
			name:          "a root oneOf",
			schema:        map[string]any{"oneOf": []any{map[string]any{"required": []any{"branch"}}, map[string]any{"required": []any{"tag"}}}},
			want:          [][]string{{"branch"}, {"tag"}},
			wantExclusive: true,
		},
		{
			name:   "a root anyOf",
			schema: map[string]any{"anyOf": []any{map[string]any{"required": []any{"name"}}, map[string]any{"required": []any{"path"}}}},
			want:   [][]string{{"name"}, {"path"}},
		},
		{
			name: "a branch the root list satisfies",
			schema: map[string]any{
				"required": []any{"project_id"},
				"anyOf":    []any{map[string]any{"required": []any{"name"}}, map[string]any{"required": []any{"project_id"}}},
			},
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, oneOf, exclusive := parameters(tc.schema, nil, nil, nil)
			if !slices.EqualFunc(oneOf, tc.want, slices.Equal[[]string]) {
				t.Errorf("oneOf = %v, want %v", oneOf, tc.want)
			}
			if exclusive != tc.wantExclusive {
				t.Errorf("exclusive = %t, want %t", exclusive, tc.wantExclusive)
			}
		})
	}
}

func TestParameters_NoAlternatives_HasNoOneOf(t *testing.T) {
	_, oneOf, exclusive := parameters(schemaOf(nil, "a"), nil, nil, nil)
	if oneOf != nil || exclusive {
		t.Errorf("oneOf = %v, exclusive = %t, want nil and false", oneOf, exclusive)
	}
}

func TestSeeAlsoIndex_SharedToolName_ResolvesToTheLaterID(t *testing.T) {
	actions := map[string]*refAction{
		"a.first":  {latest: actioncatalog.Action{IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_shared"}}},
		"b.second": {latest: actioncatalog.Action{IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_shared"}}},
		"c.none":   {},
	}
	index := seeAlsoIndex(actions)
	if index["gitlab_shared"] != "b.second" {
		t.Errorf("gitlab_shared resolves to %q, want b.second", index["gitlab_shared"])
	}
	if index["c.none"] != "c.none" || index["a.first"] != "a.first" {
		t.Errorf("IDs resolve to %q and %q, want themselves", index["c.none"], index["a.first"])
	}
	if _, ok := index[""]; ok {
		t.Error("an action without an individual tool indexed the empty name")
	}
}

func TestServedDescription_SeeAlsoClause_IsRewrittenAsTheDynamicSurfaceServesIt(t *testing.T) {
	index := map[string]string{"gitlab_widget_get": "widget.get", "widget.list": "widget.list"}
	tests := []struct {
		name   string
		action actioncatalog.Action
		want   string
	}{
		{name: "names rewritten", action: describedAs("Get it. See also: gitlab_widget_get, widget.list."), want: "Get it. See also: widget.get, widget.list."},
		{name: "unknown dropped", action: describedAs("Get it. See also: gitlab_widget_get, gitlab_gone."), want: "Get it. See also: widget.get."},
		{name: "empty clause removed", action: describedAs("Get it.\n\nSee also: gitlab_gone."), want: "Get it."},
		{name: "usage when undescribed", action: actioncatalog.Action{Usage: "Use it."}, want: "Use it."},
		{name: "usage served as it is", action: actioncatalog.Action{Usage: "Use it. See also: gitlab_widget_get, gitlab_gone."}, want: "Use it. See also: gitlab_widget_get, gitlab_gone."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := servedDescription(tt.action, index); got != tt.want {
				t.Errorf("servedDescription() = %q, want %q", got, tt.want)
			}
		})
	}
}

// describedAs is an action whose individual tool is described as text.
func describedAs(text string) actioncatalog.Action {
	return actioncatalog.Action{IndividualTool: toolutil.IndividualToolSpec{Description: text}}
}
