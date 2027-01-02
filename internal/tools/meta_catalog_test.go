// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestRegisterMetaCatalog_NilInputs verifies that each of the three nil
// combinations registers nothing and does not panic.
//
// Meta catalog registration is called from configurable startup paths, so a
// partial setup must not take the process down. Nothing inside the function
// answers for that: there is no guard in front of its loop, because either nil
// is already refused one call down and an early return here could therefore
// not be observed. That refusal is the whole contract, and this is the only
// thing holding it.
//
// The third combination is the one that earns its place, and it is the one
// this test lacked. A nil server with a real catalog is the only shape that
// walks the loop at all, so it is the only one that would notice if
// AddMetaTool ever stopped refusing a nil server; the other two never reach
// the loop body, because Groups() answers nil for a nil catalog.
func TestRegisterMetaCatalog_NilInputs(t *testing.T) {
	RegisterMetaCatalog(nil, nil)

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterMetaCatalog(server, nil)
	if names := toolNamesFromServer(t, server); len(names) != 0 {
		t.Errorf("registered tools = %v, want none from a missing catalog", names)
	}

	// A catalog carrying a group, so the loop body runs rather than being
	// skipped by an empty group list: a nil server has to be refused by
	// AddMetaTool for this to return at all.
	catalog := actioncatalog.NewCatalog()
	group := actioncatalog.NewGroup(actioncatalog.GroupOptions{ToolName: "gitlab_nil_server_probe"})
	group.SetAction(actioncatalog.Action{
		Name:  "get",
		Route: toolutil.Route(func(context.Context, map[string]any) (any, error) { return map[string]any{}, nil }),
	})
	if err := catalog.AddGroup(group); err != nil {
		t.Fatalf("AddGroup() error = %v", err)
	}
	RegisterMetaCatalog(nil, catalog)
}

// TestRegisterMetaCatalog_GroupFormatterRendersTheResult pins that a group's
// own formatter is what its registered dispatcher renders results with, and
// that the shared Markdown dispatcher only fills in for a group that declares
// none.
//
// Neither direction fails loudly. A group whose formatter is dropped still
// answers, in the shared dispatcher's rendering rather than its own; a group
// left with no formatter at all still answers too, because MakeMetaHandler
// falls back to a JSON one of its own, which is not the Markdown every other
// tool of this server serves.
func TestRegisterMetaCatalog_GroupFormatterRendersTheResult(t *testing.T) {
	const sentinel = "rendered by the group's own formatter"

	spec := toolutil.NewActionSpec("list", toolutil.RouteAction(nil,
		func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
			return struct{}{}, nil
		}), toolutil.ActionSpecOptions{
		ReadOnly:     true,
		OwnerPackage: "tools",
	})
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{
		ToolName:     "gitlab_test_formatter",
		Title:        "Formatter probe",
		Description:  "Formatter probe group.",
		OwnerPackage: "tools",
		SurfaceKind:  actioncatalog.SurfaceKindMetaGroup,
		ReadOnly:     true,
		FormatResult: func(any) *mcp.CallToolResult {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: sentinel}}}
		},
	}, []toolutil.ActionSpec{spec})
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	catalog := actioncatalog.NewCatalog()
	if addErr := catalog.AddGroup(group); addErr != nil {
		t.Fatalf("AddGroup() error = %v", addErr)
	}

	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterMetaCatalog(server, catalog)

	session := connectServerForTools(t, server)
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      "gitlab_test_formatter",
		Arguments: map[string]any{"action": "list"},
	})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	if result.IsError {
		t.Fatalf("CallTool() IsError = true: %#v", result.Content)
	}
	if len(result.Content) == 0 {
		t.Fatal("the dispatcher returned no content at all")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
	}
	if !strings.Contains(text.Text, sentinel) {
		t.Errorf("content = %q, want the group's declared formatter to have rendered it", text.Text)
	}
}

// hintProbeCatalog builds a catalog of one group, gitlab_test_hints, whose
// list action's formatter writes two next steps through HintAction: one to the
// group's own get action and one to an ID no catalog holds. The individual
// tools are gitlab_test_hints_list and gitlab_test_hints_get.
func hintProbeCatalog(t *testing.T) *actioncatalog.Catalog {
	t.Helper()
	var getID string
	route := toolutil.RouteAction(nil, func(_ context.Context, _ *gitlabclient.Client, _ struct{}) (struct{}, error) {
		return struct{}{}, nil
	})
	spec := func(name string) toolutil.ActionSpec {
		return toolutil.NewActionSpec(name, route, toolutil.ActionSpecOptions{
			ReadOnly:       true,
			OwnerPackage:   "tools",
			IndividualTool: toolutil.IndividualToolSpec{Name: "gitlab_test_hints_" + name, Title: "Hints " + name, Description: "Hint probe."},
		})
	}
	group, err := actioncatalog.GroupFromSpecs(actioncatalog.GroupOptions{
		ToolName:     "gitlab_test_hints",
		Title:        "Hint probe",
		Description:  "Hint probe group.",
		OwnerPackage: "tools",
		SurfaceKind:  actioncatalog.SurfaceKindMetaGroup,
		ReadOnly:     true,
		FormatResult: func(any) *mcp.CallToolResult {
			var b strings.Builder
			b.WriteString("## Probe\n")
			toolutil.WriteHints(&b, toolutil.HintAction(getID, "read one"), toolutil.HintAction("other.missing", "do something else"))
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: b.String()}}}
		},
	}, []toolutil.ActionSpec{spec("list"), spec("get")})
	if err != nil {
		t.Fatalf("GroupFromSpecs() error = %v", err)
	}
	catalog := actioncatalog.NewCatalog()
	if addErr := catalog.AddGroup(group); addErr != nil {
		t.Fatalf("AddGroup() error = %v", addErr)
	}
	for _, action := range catalog.Actions() {
		if action.Name == "get" {
			getID = string(action.ID)
		}
	}
	if getID == "" {
		t.Fatal("the probe catalog holds no get action")
	}
	return catalog
}

// callForText calls tool on server with arguments and returns the text of the
// first content block.
func callForText(t *testing.T, server *mcp.Server, tool string, arguments map[string]any) string {
	t.Helper()
	result, err := connectServerForTools(t, server).CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		t.Fatalf("CallTool(%s) error = %v", tool, err)
	}
	if result.IsError || len(result.Content) == 0 {
		t.Fatalf("CallTool(%s) = %#v, want a result", tool, result)
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] = %T, want TextContent", result.Content[0])
	}
	return text.Text
}

// TestRegisterMetaCatalog_NextSteps_NameTheMetaCall verifies that a next step
// a meta tool serves names the action the way the meta surface calls it, the
// group's tool with the action's name within it, and that a step naming an
// action the catalog does not hold is left as it was written (issue 1325).
//
// A meta tool's action argument refuses a canonical ID, so the hint the
// formatter wrote, "Use action '<id>'", was a call the model could not make.
func TestRegisterMetaCatalog_NextSteps_NameTheMetaCall(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "0.0.1"}, &mcp.ServerOptions{SchemaCache: testSchemaCache})
	RegisterMetaCatalog(server, hintProbeCatalog(t))

	text := callForText(t, server, "gitlab_test_hints", map[string]any{"action": "list"})
	for _, want := range []string{
		"- Use gitlab_test_hints with action 'get' to read one",
		"- Use action 'other.missing' to do something else",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(text, want) {
				t.Errorf("text = %q, want it to contain %q", text, want)
			}
		})
	}
}

// guidanceIDExample reads the example ID out of the sentence a meta tool's
// header carries about the IDs its guidance names, "so issue.list is ...".
var guidanceIDExample = regexp.MustCompile(`so ([a-z0-9_]+\.[a-z0-9_]+) is \{"action":`)

// TestMetaToolDescriptions_GuidanceIDs_AreCalledAsTheHeaderSays holds the
// sentence [toolutil.MetaToolDescriptionPrefix] puts on a meta tool with
// guidance to the catalog it describes (issue 1325). The guidance names other
// actions by canonical ID, which the meta tool's action argument refuses, and
// the sentence says how to call one: the action after the dot on the
// gitlab_<domain> meta tool, or that tool itself where it takes no action.
// Every ID any meta tool's guidance names has to be called that way, a catalog
// ID through its meta tool and a standalone ID through its own tool, and each
// sentence's example has to be an action of the tool that carries it. The
// sentence is one rule for every ID rather than a translation of each, so an
// action registered under another tool or another name would be called wrong
// by every model that read it, and this is what would notice.
func TestMetaToolDescriptions_GuidanceIDs_AreCalledAsTheHeaderSays(t *testing.T) {
	catalog := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, IncludeMCP: true})
	actions := make(map[string]actioncatalog.Action)
	for _, action := range catalog.Actions() {
		actions[string(action.ID)] = action
	}
	standalone := make(map[string]string)
	for _, spec := range StandaloneSurfaceToolSpecs(nil) {
		standalone[spec.BaseDomain+"."+spec.ActionName] = spec.Name
	}

	var catalogIDs, standaloneIDs int
	for _, group := range catalog.Groups() {
		prefix := toolutil.MetaToolDescriptionPrefix(group.ToolName, group.ActionMap())
		if example := guidanceIDExample.FindStringSubmatch(prefix); example != nil {
			if action, ok := actions[example[1]]; !ok || action.ToolName != group.ToolName {
				t.Errorf("%s gives %s as its example, which is no action of that tool", group.ToolName, example[1])
			}
		}
		named, namedStandalone := checkGuidanceIDCalls(t, group.ToolName, prefix, actions, standalone)
		catalogIDs += named
		standaloneIDs += namedStandalone
	}
	if catalogIDs == 0 || standaloneIDs == 0 {
		t.Errorf("the meta descriptions name %d catalog and %d standalone IDs, want some of each for this test to hold anything",
			catalogIDs, standaloneIDs)
	}
}

// TestMetaDescriptions_EachInstance_NameNoActionItLacks holds the description of
// every meta tool, on each build and tier, to the actions the tool routes there:
// a name of the group the instance does not have is a finding wherever it is
// written, and so is a line the instance keeps that is not one of the whole
// text's, cut. The widest catalog is served the whole text.
func TestMetaDescriptions_EachInstance_NameNoActionItLacks(t *testing.T) {
	whole := mustBuildActionCatalog(t, nil, ActionCatalogOptions{Tier: edition.Ultimate, Build: edition.BuildEnterprise})
	for _, tc := range []struct {
		name string
		opts ActionCatalogOptions
	}{
		{name: "Community Edition", opts: ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildCommunity}},
		{name: "Enterprise Edition without a license", opts: ActionCatalogOptions{Tier: edition.Free, Build: edition.BuildEnterprise}},
		{name: "Premium", opts: ActionCatalogOptions{Tier: edition.Premium, Build: edition.BuildEnterprise}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lacking := 0
			for _, group := range mustBuildActionCatalog(t, nil, tc.opts).Groups() {
				widest, _ := whole.Group(group.ToolName)
				lacking += checkNarrowedDescription(t, widest, group)
			}
			if lacking == 0 {
				t.Error("the instance lacks no action of any of its groups, so nothing was judged")
			}
		})
	}
	for _, group := range whole.Groups() {
		if want := catalogGroupDescription(group.ToolName); group.Description != want {
			t.Errorf("%s at Ultimate is not served its whole description", group.ToolName)
		}
	}
}

// checkNarrowedDescription fails the test for each action of the widest group
// that the narrower one lacks and still names, and for a single action it holds
// whose line of params went, and returns how many it lacks.
func checkNarrowedDescription(t *testing.T, widest, group actioncatalog.Group) int {
	t.Helper()
	lacking := 0
	held := group.ActionMap()
	for _, action := range widest.Actions {
		if _, routes := held[action.Name]; !routes {
			lacking++
			if standsIn(group.Description, action.Name) {
				t.Errorf("%s describes %s, which this instance does not have", group.ToolName, action.Name)
			}
			continue
		}
		line := "\n- " + action.Name + ":"
		if strings.Contains(widest.Description, line) && !strings.Contains(group.Description, line) {
			t.Errorf("%s lost the line of %s, which this instance has", group.ToolName, action.Name)
		}
	}
	return lacking
}

// standsIn reports whether text writes name with nothing a name can hold on
// either side of it. It reads the text on its own terms and not with the
// patterns that cut it, which would pass over the same names twice.
func standsIn(text, name string) bool {
	partOfName := func(char byte) bool {
		return char == '_' || '0' <= char && char <= '9' || 'a' <= char && char <= 'z' || 'A' <= char && char <= 'Z'
	}
	for start := 0; ; {
		at := strings.Index(text[start:], name)
		if at < 0 {
			return false
		}
		at += start
		end := at + len(name)
		if (at == 0 || !partOfName(text[at-1])) && (end == len(text) || !partOfName(text[end])) {
			return true
		}
		start = at + 1
	}
}

// TestDescribedActions_Narrow_CutsWhatIsAboutTheActionsLacking verifies each
// place a description names an action in: the line of its params, a list of
// names in a line, in a sentence and in a parenthesis, a family written as a
// pattern, a sentence about one action, and the line that opens a section, and
// that a word that is also an ordinary one is read as a name in a list alone.
func TestDescribedActions_Narrow_CutsWhatIsAboutTheActionsLacking(t *testing.T) {
	known := map[string]bool{}
	for _, name := range []string{"get", "delete", "hook_add", "hook_edit", "hook_delete", "epic_get", "epic_list", "epic_delete"} {
		known[name] = true
	}
	free := map[string]bool{"get": true, "hook_add": true, "hook_edit": true}
	for _, tc := range []struct {
		name string
		text string
		want string
	}{
		{"nothing named", "Manage groups. Delete is destructive.\n\nErrors: 404.", "Manage groups. Delete is destructive.\n\nErrors: 404."},
		{"the line of an action's params", "- get: id*\n- epic_get: iid*, name. Reads one.\n- hook_add: url*", "- get: id*\n- hook_add: url*"},
		{"a line of several", "- get / delete (+ force): id*\n- epic_get, hook_edit: id*", "- get: id*\n- hook_edit: id*"},
		{"a param that looks like a pattern", "- hook_add: get*, epic*", "- hook_add: get*, epic*"},
		{"a list in a sentence", "- Reads: get / epic_get / epic_list / hook_add are safe.", "- Reads: get / hook_add are safe."},
		{"a compact list keeps its separators", "Returns: one for hook_add/epic_get/hook_edit, get.", "Returns: one for hook_add/hook_edit, get."},
		{"a family", "Returns: a list for epic_*. The hook for hook_*. All for *_get.", "Returns: The hook for hook_*."},
		{"a sentence about one", "Hooks run. epic_delete cannot be undone. Use get.", "Hooks run. Use get."},
		{"a parenthesis", "Reads: get (Premium adds epic_get, epic_list).", "Reads: get."},
		{"a sentence in a parenthesis", "Errors: 400 (hint: send an id. Prefer epic_get), 404.", "Errors: 400 (hint: send an id), 404."},
		{"a parenthesis that never closes", "Hooks run. Reads get (or epic_get", "Hooks run. "},
		{"a parenthesis with nothing about them", "Send it (as is (whole)) to hook_add.", "Send it (as is (whole)) to hook_add."},
		{"a param of one", "- hook_add.url is https.\n- epic_get.iid is the number in the address.\n- Send delete.force to skip it.", "- hook_add.url is https."},
		{"a dotted word that names no action", "Reads GitLab.com and v1.2, e.g. get.", "Reads GitLab.com and v1.2, e.g. get."},
		{"a verb is not the action", "Hooks go first, delete them. hook_delete removes one.", "Hooks go first, delete them. "},
		{"a label with nothing left", "One.\nSide effects: epic_delete closes it.\nTwo.", "One.\nTwo."},
		{"a section", "Hooks:\n- hook_add: url*\n\nEpics (see epic_get):\n- epic_get: iid*\n- epic_list\n\nErrors: 404.", "Hooks:\n- hook_add: url*\n\nErrors: 404."},
		{"a section opened by a sentence, with no blank line after", "Epics: a path for all.\n- epic_get: iid*\nErrors: 404.", "Errors: 404."},
		{"two names that no list joins", "Send hook_add epic_get in turn. Use get.", "Use get."},
		{"two names that no list joins, both there", "Call hook_add then hook_edit. Call hook_add hook_edit.", "Call hook_add then hook_edit. Call hook_add hook_edit."},
		{"an entry that ends in a colon", "- hook_add:\n- epic_get:", "- hook_add:"},
		{"a text that opens with a space", " epic_get reads one. Use get.", "Use get."},
		{"the last section", "Hooks:\n- hook_add: url*\n\nEpics:\n- epic_get: iid*", "Hooks:\n- hook_add: url*"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (describedActions{known: known, served: free}).narrow(tc.text); got != strings.TrimRight(tc.want, " ") {
				t.Errorf("narrow() = %q, want %q", got, tc.want)
			}
			if got := (describedActions{known: known, served: known}).narrow(tc.text); got != tc.text {
				t.Errorf("narrow() with every action = %q, want the text as it was", got)
			}
		})
	}
}

// guidanceDottedWord is a dotted word of a meta description's header, which
// may be a canonical ID, an action and parameter pair, or neither.
var guidanceDottedWord = regexp.MustCompile(`[a-z0-9_]+\.[a-z0-9_]+`)

// checkGuidanceIDCalls fails the test for each canonical ID the header of the
// meta tool toolName names that is not called the way the header says, and
// returns how many catalog and standalone IDs it named.
func checkGuidanceIDCalls(t *testing.T, toolName, prefix string, actions map[string]actioncatalog.Action, standalone map[string]string) (catalogIDs, standaloneIDs int) {
	t.Helper()
	for _, id := range guidanceDottedWord.FindAllString(prefix, -1) {
		domain, name, _ := strings.Cut(id, ".")
		if action, ok := actions[id]; ok {
			catalogIDs++
			if action.ToolName != "gitlab_"+domain || action.Name != name {
				t.Errorf("%s names %s, which the meta surface calls as %s with action %q, not as gitlab_%s with action %q",
					toolName, id, action.ToolName, action.Name, domain, name)
			}
			continue
		}
		if tool, ok := standalone[id]; ok {
			standaloneIDs++
			if tool != "gitlab_"+domain {
				t.Errorf("%s names the standalone %s, whose tool is %s, not gitlab_%s", toolName, id, tool, domain)
			}
		}
	}
	return catalogIDs, standaloneIDs
}
