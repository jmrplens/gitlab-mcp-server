// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// tier_params_test.go pins how a call sending a param its action's tier left
// out of the served schema is answered before the SDK validates it (issue
// 1239): with the tier it needs, on the individual surface and on meta, the
// rest left where it was going.
package toolvisibility

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/config"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabtools "github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// freeIndex is the index a server of surface publishes over the Free catalog,
// served at a pinned Free tier.
func freeIndex(t *testing.T, surface string) *ToolActions {
	t.Helper()
	catalog, err := gitlabtools.SharedBaseCatalog(false, gitlabtools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("SharedBaseCatalog() error = %v", err)
	}
	return NewToolActions(surface, catalog).ServedAt(edition.Served{Tier: edition.Free, Pinned: true, Build: edition.BuildEnterprise})
}

// boardListTool is the individual tool project.board_list_create is served as.
func boardListTool(t *testing.T) string {
	t.Helper()
	return individualTool(t, "project.board_list_create")
}

// individualTool is the individual tool a Free action is served as.
func individualTool(t *testing.T, id actioncatalog.ActionID) string {
	t.Helper()
	catalog, err := gitlabtools.SharedBaseCatalog(false, gitlabtools.ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise, IncludeMCP: true})
	if err != nil {
		t.Fatalf("SharedBaseCatalog() error = %v", err)
	}
	action, ok := catalog.Action(id)
	if !ok {
		t.Fatalf("the Free catalog holds no %s", id)
	}
	return action.IndividualTool.Name
}

// dispatchMeta runs the call of req as the meta tool called name does, through
// the dispatcher over routes.
func dispatchMeta(ctx context.Context, t *testing.T, name string, routes toolutil.ActionMap, req mcp.Request) (mcp.Result, error) {
	t.Helper()
	var input toolutil.MetaToolInput
	if err := json.Unmarshal(req.GetParams().(*mcp.CallToolParamsRaw).Arguments, &input); err != nil {
		t.Fatalf("the arguments of the call do not decode: %v", err)
	}
	result, _, err := toolutil.MakeMetaHandler(name, routes, nil)(ctx, &mcp.CallToolRequest{}, input)
	return result, err
}

// TestNarrowedCallMiddleware_TierPrunedParam_IsAnsweredWithItsTier drives the
// middleware with the Free catalog's index and checks a new board list sending
// the Premium assignee_id is answered with the tier it needs on the
// individual surface, where the SDK would refuse it as an unexpected property,
// and on meta, where the middleware leaves it to the dispatcher, and logged
// once under the name the answer calls it by, tool/action on meta, and that a
// call sending only served params is passed on with the session's tier for the
// dispatcher.
func TestNarrowedCallMiddleware_TierPrunedParam_IsAnsweredWithItsTier(t *testing.T) {
	individual := boardListTool(t)
	const sentence = `param "assignee_id" needs GitLab Premium or Ultimate, and this deployment is configured for GitLab Free, so the action's schema at this tier leaves it out and nothing was sent.`
	cases := []struct {
		name      string
		surface   string
		tool      string
		arguments string
		want      string
		logged    string
	}{
		{
			name: "individual", surface: config.ToolSurfaceIndividual, tool: individual,
			arguments: `{"project_id":"42","board_id":7,"assignee_id":5}`, want: individual + ": " + sentence, logged: individual,
		},
		{
			name: "meta", surface: config.ToolSurfaceMeta, tool: "gitlab_project",
			arguments: `{"action":"board_list_create","params":{"project_id":"42","board_id":7,"assignee_id":5}}`, want: "gitlab_project/board_list_create: " + sentence,
			logged: "gitlab_project/board_list_create",
		},
		{
			name: "meta, below the root", surface: config.ToolSurfaceMeta, tool: "gitlab_issue",
			arguments: `{"action":"work_item_saved_view_create","params":{"namespace_path":"g","name":"v","filters":{"search":"x","not":{"weight":"3"}}}}`,
			want:      "gitlab_issue/work_item_saved_view_create: " + strings.Replace(sentence, "assignee_id", "filters.not.weight", 1),
			logged:    "gitlab_issue/work_item_saved_view_create",
		},
		{
			name: "individual, in the entry of a list and another case", surface: config.ToolSurfaceIndividual, tool: individualTool(t, "branch.protect"),
			arguments: `{"project_id":"42","branch_name":"main","allowed_to_push":[{"access_level":40},{"Member_Role_ID":5}]}`,
			want:      individualTool(t, "branch.protect") + `: param "allowed_to_push[1].member_role_id" needs GitLab Ultimate, and `,
			logged:    individualTool(t, "branch.protect"),
		},
		{
			name: "individual, a null that would clear a setting", surface: config.ToolSurfaceIndividual, tool: individualTool(t, "admin.settings_update"),
			arguments: `{"settings":{"signup_enabled":true,"npm_package_requests_forwarding":null}}`,
			want:      individualTool(t, "admin.settings_update") + ": " + strings.Replace(sentence, "assignee_id", "settings.npm_package_requests_forwarding", 1),
			logged:    individualTool(t, "admin.settings_update"),
		},
		{
			name: "individual, one value of a param", surface: config.ToolSurfaceIndividual, tool: individualTool(t, "issue.link_create"),
			arguments: `{"project_id":"42","issue_iid":1,"target_project_id":"42","target_issue_iid":"2","link_type":"blocks"}`,
			want:      individualTool(t, "issue.link_create") + ": " + strings.Replace(sentence, "assignee_id", "link_type=blocks", 1),
			logged:    individualTool(t, "issue.link_create"),
		},
		{
			name: "individual, a level", surface: config.ToolSurfaceIndividual, tool: individualTool(t, "group.group_member_add"),
			arguments: `{"group_id":"42","user_id":1,"access_level":5}`,
			want:      individualTool(t, "group.group_member_add") + ": " + strings.Replace(sentence, "assignee_id", "access_level=5", 1),
			logged:    individualTool(t, "group.group_member_add"),
		},
		{
			name: "meta, one value of a list", surface: config.ToolSurfaceMeta, tool: "gitlab_issue",
			arguments: `{"action":"work_item_list","params":{"full_path":"g","types":["ISSUE","EPIC"]}}`,
			want:      "gitlab_issue/work_item_list: " + strings.Replace(sentence, "assignee_id", "types[1]=EPIC", 1),
			logged:    "gitlab_issue/work_item_list",
		},
	}
	reached := &mcp.CallToolResult{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logged bytes.Buffer
			original := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, nil)))
			t.Cleanup(func() { slog.SetDefault(original) })
			index := freeIndex(t, tc.surface)
			next := func(ctx context.Context, _ string, req mcp.Request) (mcp.Result, error) {
				group, dispatched := index.groups[tc.tool]
				if !dispatched {
					return reached, nil
				}
				return dispatchMeta(ctx, t, tc.tool, group.routes, req)
			}
			result, err := NarrowedCallMiddleware(func() *ToolActions { return index })(next)(context.Background(), methodToolsCall, metaCall(tc.tool, tc.arguments))
			if text := answeredText(t, result, err, reached); !strings.HasPrefix(text, tc.want) {
				t.Errorf("NarrowedCallMiddleware text = %q, want it to begin %q", text, tc.want)
			}
			for _, field := range []string{`"msg":"tool call refused"`, `"tool":"` + tc.logged + `"`, `"reason":"invalid_params"`} {
				t.Run(field, func(t *testing.T) {
					if strings.Count(logged.String(), field) != 1 {
						t.Errorf("the log does not carry %s once:\n%s", field, logged.String())
					}
				})
			}
		})
	}

	t.Run("a call sending only served params carries the session's tier on", func(t *testing.T) {
		index := freeIndex(t, config.ToolSurfaceMeta)
		var handed *mcp.CallToolResult
		dispatch := func(ctx context.Context, _ string, _ mcp.Request) (mcp.Result, error) {
			handler := toolutil.MakeMetaHandler("gitlab_project", index.groups["gitlab_project"].routes, nil)
			handed, _, _ = handler(ctx, &mcp.CallToolRequest{}, toolutil.MetaToolInput{Action: "board_list_create", Params: map[string]any{"project_id": "42", "board_id": 7, "milestone_id": 3}})
			return handed, nil
		}
		if _, err := NarrowedCallMiddleware(func() *ToolActions { return index })(dispatch)(context.Background(), methodToolsCall,
			metaCall("gitlab_project", `{"action":"board_list_create","params":{"project_id":"42","board_id":7}}`)); err != nil {
			t.Fatalf("NarrowedCallMiddleware error = %v", err)
		}
		if text := handed.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, "this deployment is configured for GitLab Free") {
			t.Errorf("the dispatcher answered %q, want the session's tier it was handed named", text)
		}
	})
}

// TestNarrowedCallMiddleware_AnEmptyTierPrunedMember_IsTakenOutOfTheCall
// verifies a paid member below the root that says nothing, which the check
// lets through, does not reach the SDK, whose schema would refuse it as an
// unexpected property: the call goes on without it, every other value as it
// was sent, and the request the client's session holds is not written to. A
// call with nothing to take out goes on as the same request.
func TestNarrowedCallMiddleware_AnEmptyTierPrunedMember_IsTakenOutOfTheCall(t *testing.T) {
	protect := individualTool(t, "branch.protect")
	view := individualTool(t, "issue.work_item_saved_view_create")
	for _, tc := range []struct {
		name      string
		surface   string
		tool      string
		arguments string
		want      string
	}{
		{
			name: "individual, in the entry of a list", surface: config.ToolSurfaceIndividual, tool: protect,
			arguments: `{"project_id":9007199254740993,"branch_name":"main","allowed_to_push":[{"access_level":40,"Member_Role_ID":null}]}`,
			want:      `{"allowed_to_push":[{"access_level":40}],"branch_name":"main","project_id":9007199254740993}`,
		},
		{
			name: "individual, in an object", surface: config.ToolSurfaceIndividual, tool: view,
			arguments: `{"namespace_path":"g","name":"v","filters":{"search":"x","weight":"","not":{"weight":null}}}`,
			want:      `{"filters":{"not":{},"search":"x"},"name":"v","namespace_path":"g"}`,
		},
		{
			name: "meta", surface: config.ToolSurfaceMeta, tool: "gitlab_issue",
			arguments: `{"action":"work_item_saved_view_create","params":{"name":"v","filters":{"weight":""}},"other":1}`,
			want:      `{"action":"work_item_saved_view_create","other":1,"params":{"filters":{},"name":"v"}}`,
		},
		{
			name: "nothing to take out", surface: config.ToolSurfaceIndividual, tool: view,
			arguments: `{"namespace_path":"g", "name":"v", "filters":{"search":""}}`,
		},
		{
			name: "arguments that are no JSON, left to the SDK", surface: config.ToolSurfaceIndividual, tool: view,
			arguments: `{"filters":{"weight":""},}`,
		},
		{
			name: "an action its group does not route", surface: config.ToolSurfaceMeta, tool: "gitlab_issue",
			arguments: `{"action":"nope","params":{"filters":{"weight":""}}}`,
		},
		{
			name: "params that are no object", surface: config.ToolSurfaceMeta, tool: "gitlab_issue",
			arguments: `{"action":"work_item_saved_view_create","params":["filters"]}`,
		},
		{
			name: "a list that holds a value the tier lacks and no member", surface: config.ToolSurfaceMeta, tool: "gitlab_issue",
			arguments: `{"action":"work_item_get","params":{"include":[1,2]}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index := freeIndex(t, tc.surface)
			sent := metaCall(tc.tool, tc.arguments)
			var passed mcp.Request
			next := func(_ context.Context, _ string, req mcp.Request) (mcp.Result, error) {
				passed = req
				return &mcp.CallToolResult{}, nil
			}
			if result, err := NarrowedCallMiddleware(func() *ToolActions { return index })(next)(context.Background(), methodToolsCall, sent); err != nil || passed == nil {
				t.Fatalf("NarrowedCallMiddleware = %+v, %v; want the call passed on", result, err)
			}
			if tc.want == "" {
				if passed != sent {
					t.Errorf("the call went on as another request, want the one sent")
				}
				return
			}
			raw, _ := passed.GetParams().(*mcp.CallToolParamsRaw)
			if raw == nil || raw.Name != tc.tool || string(raw.Arguments) != tc.want {
				t.Errorf("the call went on as %+v, want %s with %s", raw, tc.tool, tc.want)
			}
			if held, _ := sent.GetParams().(*mcp.CallToolParamsRaw); string(held.Arguments) != tc.arguments {
				t.Errorf("the request sent now holds %s, want it left as %s", held.Arguments, tc.arguments)
			}
		})
	}
}

// TestToolActions_WithoutEmptyPruned_AListWithNoMember_IsNotDecoded holds what
// the middleware spends on a call whose long list the tier lacks one value of,
// and no member: a scan of the names. Decoding the arguments to find nothing to
// take out allocates for every entry, and a request body has room for two
// million, so the count is held far below one for each.
func TestToolActions_WithoutEmptyPruned_AListWithNoMember_IsNotDecoded(t *testing.T) {
	const entries = 20_000
	index := freeIndex(t, config.ToolSurfaceMeta)
	list := strings.TrimSuffix(strings.Repeat("1,", entries), ",")
	arguments := json.RawMessage(`{"action":"work_item_get","params":{"include":[` + list + `]}}`)
	if route, _, _ := index.paramsRoute("gitlab_issue", arguments); !slices.Contains(toolutil.TierPrunedRoots(route), "include") {
		t.Fatal("the Free tier serves every value of include, so the call says nothing of the check")
	}
	allocated := testing.AllocsPerRun(5, func() {
		if _, changed := index.withoutEmptyPruned("gitlab_issue", arguments); changed {
			t.Error("withoutEmptyPruned() took something out of a list of numbers")
		}
	})
	if allocated > entries/10 {
		t.Errorf("withoutEmptyPruned() allocated %.0f times over a list of %d numbers, want the list skipped and not decoded", allocated, entries)
	}
}

// TestNarrowedCallMiddleware_AFieldTheInputExplains_IsAnsweredWithTheReason
// verifies that an entry field a new branch rule has no use for is answered
// with why and what to send instead, where the SDK would call it unexpected, on
// the individual surface and on meta alike. A call that names none, one whose
// field nobody explains, one of an action whose input explains none and one
// whose arguments are no object go on as they came.
func TestNarrowedCallMiddleware_AFieldTheInputExplains_IsAnsweredWithTheReason(t *testing.T) {
	protect := individualTool(t, "branch.protect")
	const entryID = "An id and _destroy name an entry the rule already has, and a new rule has none."
	for _, tc := range []struct {
		name      string
		surface   string
		tool      string
		arguments string
		want      []string
	}{
		{
			"individual, the id of an entry", config.ToolSurfaceIndividual, protect,
			`{"project_id":"42","branch_name":"main","allowed_to_push":[{"id":7,"deploy_key_id":1}]}`,
			[]string{protect + ": invalid params for this action: ", `unknown field "id"`, entryID, "branch.update_protected"},
		},
		{
			"individual, a deploy key that merges", config.ToolSurfaceIndividual, protect,
			`{"project_id":"42","branch_name":"main","allowed_to_merge":[{"deploy_key_id":1}]}`,
			[]string{protect + ": ", `unknown field "deploy_key_id"`, "give it in allowed_to_push"},
		},
		{
			"meta, the removal of an entry", config.ToolSurfaceMeta, "gitlab_branch",
			`{"action":"protect","params":{"project_id":"42","branch_name":"main","allowed_to_push":[{"_destroy":true}]}}`,
			[]string{"gitlab_branch/protect: ", `unknown field "_destroy"`, entryID},
		},
		{
			"individual, beside an empty member of a paid tier", config.ToolSurfaceIndividual, protect,
			`{"project_id":"42","branch_name":"main","allowed_to_push":[{"access_level":40,"group_id":"","id":7}]}`,
			[]string{protect + ": ", `unknown field "id"`, entryID},
		},
		{
			"meta, beside an empty member of a paid tier", config.ToolSurfaceMeta, "gitlab_branch",
			`{"action":"protect","params":{"project_id":"42","branch_name":"main","allowed_to_push":[{"access_level":40,"group_id":"","id":7}]}}`,
			[]string{"gitlab_branch/protect: ", `unknown field "id"`, entryID},
		},
		{"params of the schema", config.ToolSurfaceIndividual, protect, `{"project_id":"42","branch_name":"main"}`, nil},
		{"a field nobody explains", config.ToolSurfaceIndividual, protect, `{"project_id":"42","branch":"main"}`, nil},
		{"arguments that are no object", config.ToolSurfaceIndividual, protect, `[1]`, nil},
		{"an action that explains none", config.ToolSurfaceIndividual, individualTool(t, "branch.get"), `{"project_id":"42","id":7}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			index := freeIndex(t, tc.surface)
			reached := &mcp.CallToolResult{}
			next := func(context.Context, string, mcp.Request) (mcp.Result, error) { return reached, nil }
			result, err := NarrowedCallMiddleware(func() *ToolActions { return index })(next)(context.Background(), methodToolsCall, metaCall(tc.tool, tc.arguments))
			if tc.want == nil {
				if err != nil || result != mcp.Result(reached) {
					t.Fatalf("NarrowedCallMiddleware = %+v, %v; want the call passed on", result, err)
				}
				return
			}
			text := answeredText(t, result, err, reached)
			for _, part := range tc.want {
				if !strings.Contains(text, part) {
					t.Errorf("NarrowedCallMiddleware text = %q, want it to contain %q", text, part)
				}
			}
		})
	}
}

// TestToolActions_TierPrunedRefusal_LeavesEveryOtherCallAlone verifies the
// calls the check does not answer: a call sending only served params, one
// whose params cannot be read, a tool that runs no route of this index, a meta
// tool, and an index nothing told the tier.
func TestToolActions_TierPrunedRefusal_LeavesEveryOtherCallAlone(t *testing.T) {
	meta := freeIndex(t, config.ToolSurfaceMeta)
	individual := freeIndex(t, config.ToolSurfaceIndividual)
	untold := freeIndex(t, config.ToolSurfaceIndividual)
	untold.servedKnown = false
	cases := []struct {
		name      string
		index     *ToolActions
		tool      string
		arguments string
	}{
		{name: "only served params", index: individual, tool: boardListTool(t), arguments: `{"project_id":"42","board_id":7}`},
		{name: "only served members of an object with pruned ones", index: individual, tool: individualTool(t, "issue.work_item_saved_view_create"), arguments: `{"filters":{"search":"x","weight":""}}`},
		{name: "a meta tool, whose dispatcher answers", index: meta, tool: "gitlab_project", arguments: `{"action":"board_list_create","params":{"assignee_id":5}}`},
		{name: "a pruned name the arguments cannot decode", index: individual, tool: boardListTool(t), arguments: `{"assignee_id":5,}`},
		{name: "arguments that are no object", index: individual, tool: boardListTool(t), arguments: `"assignee_id"`},
		{name: "a tool this index runs no route of", index: individual, tool: "gitlab_nothing", arguments: `{"assignee_id":5}`},
		{name: "an index nothing told the tier", index: untold, tool: boardListTool(t), arguments: `{"assignee_id":5}`},
		{name: "a route nothing was pruned from", index: individual, tool: individualTool(t, "branch.get"), arguments: `{"assignee_id":5}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if refusal, callName := tc.index.TierPrunedRefusal(tc.tool, json.RawMessage(tc.arguments)); refusal != nil || callName != "" {
				t.Errorf("TierPrunedRefusal() = %+v, %q; want nil and no name", refusal, callName)
			}
		})
	}
	t.Run("an object this cannot read whole names no params", func(t *testing.T) {
		for _, raw := range []string{`{"params":{"a":1},"params":{"b":2}}`, `{"params":}`, `{"params":{"a":1}`, `{"other":{"b":1,"b":2},"params":{"a":1}}`, `{"params":{"a":1},"other":{"b":1,"b":2}}`, ``} {
			t.Run(raw, func(t *testing.T) {
				if got := paramsMember(json.RawMessage(raw)); got != nil {
					t.Errorf("paramsMember(%s) = %s, want nil", raw, got)
				}
			})
		}
		if got := string(paramsMember(json.RawMessage(`{"other":1,"params":{"a":1}}`))); got != `{"a":1}` {
			t.Errorf("paramsMember() = %s, want the params object", got)
		}
	})
	// An array whose strings and values alternate like an object's members is
	// still no object: its strings are never read as names, which a decoder
	// that only refused to start on an error would do.
	t.Run("a value that is no object has no members", func(t *testing.T) {
		if got := paramsMember(json.RawMessage(`["params",{"a":1}]`)); got != nil {
			t.Errorf("paramsMember() = %s, want nil", got)
		}
		if namesAny(json.RawMessage(`["assignee_id",5]`), []string{"assignee_id"}) {
			t.Error("namesAny() read an array's string as a member name")
		}
	})
	// A value that names a member twice cannot be skipped, and reading stops
	// there: a name after it is no member this read.
	t.Run("a value that cannot be skipped ends the names", func(t *testing.T) {
		if namesAny(json.RawMessage(`{"other":{"b":1,"b":2},"assignee_id":5}`), []string{"assignee_id"}) {
			t.Error("namesAny() read a name past a value it could not skip")
		}
		if !namesAny(json.RawMessage(`{"other":{"b":1,"c":2},"assignee_id":5}`), []string{"assignee_id"}) {
			t.Error("namesAny() missed a name after a value it can skip")
		}
	})
	t.Run("a nil index", func(t *testing.T) {
		var none *ToolActions
		if none.ServedAt(edition.Served{Tier: edition.Free, Pinned: true, Build: edition.BuildEnterprise}) != nil {
			t.Error("ServedAt() on a nil index returned one")
		}
	})
}
