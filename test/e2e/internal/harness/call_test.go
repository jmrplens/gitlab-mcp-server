// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// call_test.go covers what a test learns from an answer: which class of
// failure it was, what the answer decodes into, and when a call is worth
// sending again.
//
// The classification is the part worth pinning hardest. A refusal reaches the
// client as text, so the only thing that separates a destructive call refused
// for want of a confirmation from a plain 404 is what the server wrote, and a
// harness that classified both as "tool error" would let a test assert the
// wrong refusal and pass.

package harness

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2ecalls"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actiongrants"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// errorResult builds the shape every refusal this server makes arrives in: an
// error result whose first text block carries the reason.
func errorResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// TestClassify_EveryRefusal_LandsInItsOwnClass pins how an answer is read.
//
// The markers are the server's own wording, so each case here is a sentence
// the product writes: the confirmation guard's instruction, the dispatcher's
// unknown-action message, its missing-parameter message, and GitLab's own
// statuses.
func TestClassify_EveryRefusal_LandsInItsOwnClass(t *testing.T) {
	cases := []struct {
		name        string
		text        string
		wantFailure Failure
		wantOutcome string
	}{
		{
			name:        "needs confirmation",
			text:        "Confirm gitlab_project_delete? This action may be irreversible. The connected client cannot prompt for confirmation. Re-send with confirm=true only after the user explicitly approves this operation.",
			wantFailure: FailureNeedsConfirmation,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalNeedsConfirmation),
		},
		{
			name:        "unknown action",
			text:        `gitlab_issue: unknown action "explode". Valid actions: create, get, list`,
			wantFailure: FailureUnknownAction,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalUnknownAction),
		},
		{
			// The dynamic dispatcher's wording for an action a scope or the
			// operator withheld, which the server logs as unknown_action.
			name:        "withheld by the operator",
			text:        `gitlab_execute_action: action "issue.create" exists but is not available: this deployment is configured to withhold it, so a narrowed action surface was built. Ask the operator to enable it; do not report the capability as missing.`,
			wantFailure: FailureUnknownAction,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalUnknownAction),
		},
		{
			name:        "withheld by the credential",
			text:        `gitlab_execute_action: action "admin.metadata_get" exists but is not available to this session: this server serves this action's group only to a credential carrying the admin_mode scope and the credential in use does not carry it, so a narrowed action surface was built for it. Reauthorize with the admin_mode scope to use it; do not report the capability as missing.`,
			wantFailure: FailureUnknownAction,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalUnknownAction),
		},
		{
			name:        "withheld by the build",
			text:        `gitlab_release: action "evidence_create" is not available: it needs GitLab Enterprise Edition, and this GitLab is Community Edition, which does not have it. GitLab Enterprise Edition has it, without a license as well.`,
			wantFailure: FailureUnknownAction,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalUnknownAction),
		},
		{
			name:        "missing params",
			text:        "gitlab_issue/get: missing required params: project_id, issue_iid. Put action-specific fields under params.",
			wantFailure: FailureInvalidParams,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalInvalidParams),
		},
		{
			name:        "params required",
			text:        "gitlab_issue/get: 'params' is required for this action. Required params: project_id.",
			wantFailure: FailureInvalidParams,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalInvalidParams),
		},
		{
			// The SDK's schema validation, which is what a meta tool answers
			// for an action its group no longer carries.
			name:        "schema refused the argument",
			text:        `validating "arguments": validating root: validating /properties/action: enum: delete does not equal any of: [get list]`,
			wantFailure: FailureInvalidParams,
			wantOutcome: e2ecalls.RefusedOutcome(toolutil.RefusalInvalidParams),
		},
		{
			name:        "not found",
			text:        "get issue: 404 Not Found",
			wantFailure: FailureNotFound,
			wantOutcome: e2ecalls.RefusedOutcome(string(FailureNotFound)),
		},
		{
			name:        "forbidden",
			text:        "delete project: 403 Forbidden",
			wantFailure: FailureForbidden,
			wantOutcome: e2ecalls.RefusedOutcome(string(FailureForbidden)),
		},
		{
			// The status GitLab answered decides, not the ones the hint
			// names: this hint mentions 404 and the answer was 401.
			name:        "the hint names other statuses",
			text:        "list group SAML links: authentication failed. Suggestion: self-managed instances without SAML SSO can return 401 or 404: GET http://gitlab.example/api/v4/groups/117/saml_group_links: 401 {message: 401 Unauthorized}",
			wantFailure: FailureForbidden,
			wantOutcome: e2ecalls.RefusedOutcome(string(FailureForbidden)),
		},
		{
			// A number in the request's path is not a status.
			name:        "the path carries a status-like number",
			text:        "set hook variable: GitLab rejected the request: PUT http://gitlab.example/api/v4/groups/404/hooks/403/url_variables/x: 422 {error: Illegal key or value}",
			wantFailure: FailureToolError,
			wantOutcome: e2ecalls.OutcomeToolError,
		},
		{
			// The individual surface's not-found card names no status.
			name:        "not found card",
			text:        "## Snippet Not Found\n\nThe snippet **12** does not exist or is not accessible with your current permissions.",
			wantFailure: FailureNotFound,
			wantOutcome: e2ecalls.RefusedOutcome(string(FailureNotFound)),
		},
		{
			name:        "anything else",
			text:        "create branch: branch already exists",
			wantFailure: FailureToolError,
			wantOutcome: e2ecalls.OutcomeToolError,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			answer := classify(errorResult(testCase.text), nil)

			if answer.failure != testCase.wantFailure {
				t.Errorf("failure = %q, want %q", answer.failure, testCase.wantFailure)
			}
			if answer.outcome != testCase.wantOutcome {
				t.Errorf("outcome = %q, want %q", answer.outcome, testCase.wantOutcome)
			}
			if answer.ok() {
				t.Error("a refused call reports itself as having run")
			}
		})
	}
}

// TestRefusedByGitLab_OnlyAnAnswerGitLabGave reads the error Try builds from
// each kind of unhappy answer and holds it to whether GitLab gave the
// answer: a 404, a permission refusal and a tool error carrying GitLab's
// status are; a handler's refusal before any request, a dispatcher's refusal
// of the arguments or of the action, a protocol error and no error at all are
// not. A scenario that drove a call at GitLab's refusal used to pass on any
// error, including a refusal the server made before sending anything.
func TestRefusedByGitLab_OnlyAnAnswerGitLabGave(t *testing.T) {
	tryError := func(answer callResult) error { return errors.New(answer.describe()) }
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "not found", err: tryError(classify(errorResult("get package: GET http://gitlab.example/api/v4/projects/7/packages/helm/stable/charts/x.tgz: 404 {message: 404 Not Found}"), nil)), want: true},
		{name: "forbidden", err: tryError(classify(errorResult("download: GET http://gitlab.example/api/v4/projects/7/packages/rpm/1/x.rpm: 401 {message: 401 Unauthorized}"), nil)), want: true},
		{name: "another status GitLab answered", err: tryError(classify(errorResult("create: POST http://gitlab.example/api/v4/projects/404/x: 422 {error: invalid}"), nil)), want: true},
		{name: "a handler's refusal before any request", err: tryError(classify(errorResult("package_nuget_index: project_id must be the numeric project ID, which GitLab's NuGet routes require; read it with project.get"), nil))},
		{name: "a dispatcher's refusal of the arguments", err: tryError(classify(errorResult("missing required params: project_id"), nil))},
		{name: "an action the dispatcher does not know", err: tryError(classify(errorResult(`unknown action "package.nope"`), nil))},
		{name: "a protocol error", err: tryError(classify(nil, errors.New("calling tool: unknown tool")))},
		{name: "no error", err: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RefusedByGitLab(tc.err); got != tc.want {
				t.Errorf("RefusedByGitLab(%v) = %t, want %t", tc.err, got, tc.want)
			}
		})
	}
}

// TestClassify_Success_IsOk checks that an ordinary answer is not classified
// as anything.
func TestClassify_Success_IsOk(t *testing.T) {
	answer := classify(&mcp.CallToolResult{StructuredContent: map[string]any{"id": 1}}, nil)

	if !answer.ok() {
		t.Fatalf("a successful call was classified %q: %s", answer.outcome, answer.describe())
	}
	if answer.outcome != e2ecalls.OutcomeOK {
		t.Errorf("outcome = %q, want %q", answer.outcome, e2ecalls.OutcomeOK)
	}
}

// TestClassify_SafeModePreview_IsAPreviewOnBothSurfaceShapes checks that a
// blocked mutation is recognized however the surface answered it.
//
// The dispatchers answer with the preview as structured content and the
// individual surface answers with the card. A classifier that read one of them
// would count half the previews as ordinary successes, which is the worst
// possible answer: the test would believe the mutation happened.
func TestClassify_SafeModePreview_IsAPreviewOnBothSurfaceShapes(t *testing.T) {
	preview := toolutil.NewSafeModePreview("project.delete", map[string]any{"project_id": 7})
	structured := map[string]any{}
	encoded, err := json.Marshal(preview)
	if err != nil {
		t.Fatalf("encoding the preview: %v", err)
	}
	if err = json.Unmarshal(encoded, &structured); err != nil {
		t.Fatalf("decoding the preview into a map: %v", err)
	}

	cases := []struct {
		name   string
		result *mcp.CallToolResult
	}{
		{
			name:   "structured, as the dispatchers answer",
			result: &mcp.CallToolResult{StructuredContent: structured},
		},
		{
			name: "card, as the individual surface answers",
			result: &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: toolutil.FormatSafeModePreviewMarkdown(preview)}},
			},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			answer := classify(testCase.result, nil)

			if answer.failure != FailureSafeMode {
				t.Errorf("failure = %q, want %q", answer.failure, FailureSafeMode)
			}
			if answer.outcome != e2ecalls.OutcomePreview {
				t.Errorf("outcome = %q, want %q", answer.outcome, e2ecalls.OutcomePreview)
			}
			if !strings.Contains(answer.text, "project.delete") {
				t.Errorf("the preview does not name the action it blocked: %q", answer.text)
			}
		})
	}
}

// TestClassify_NoAnswer_IsAProtocolOrTransportFailure checks the two ways a
// call comes back without being a tool outcome at all.
//
// They are kept apart because they mean different things: a JSON-RPC error is
// the server answering, and a dropped connection is the server or GitLab
// having gone away, which is the only one worth sending again.
func TestClassify_NoAnswer_IsAProtocolOrTransportFailure(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		result      *mcp.CallToolResult
		wantOutcome string
	}{
		{name: "json-rpc error", err: errors.New("method not found"), wantOutcome: e2ecalls.OutcomeProtocolError},
		{name: "dropped connection", err: errors.New("write |1: broken pipe"), wantOutcome: e2ecalls.OutcomeTransportError},
		{name: "nothing at all", wantOutcome: e2ecalls.OutcomeProtocolError},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			answer := classify(testCase.result, testCase.err)

			if answer.outcome != testCase.wantOutcome {
				t.Errorf("outcome = %q, want %q", answer.outcome, testCase.wantOutcome)
			}
			if answer.failure != FailureProtocolError {
				t.Errorf("failure = %q, want %q", answer.failure, FailureProtocolError)
			}
			if answer.err == nil {
				t.Error("an answer that never arrived carries no error")
			}
		})
	}
}

// TestDecodeResult_StructuredFirstThenText pins the decoding order.
//
// The fallback is not theoretical: a tool whose output schema the SDK could
// not derive answers with text alone, and a decoder that read only structured
// content would hand the test an empty object and no error.
func TestDecodeResult_StructuredFirstThenText(t *testing.T) {
	type answer struct {
		ID   int    `json:"id"`
		Name string `json:"name"`
	}

	cases := []struct {
		name   string
		result *mcp.CallToolResult
		want   answer
	}{
		{
			name:   "structured content",
			result: &mcp.CallToolResult{StructuredContent: map[string]any{"id": 7, "name": "from structured"}},
			want:   answer{ID: 7, Name: "from structured"},
		},
		{
			name:   "text fallback",
			result: &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"id":9,"name":"from text"}`}}},
			want:   answer{ID: 9, Name: "from text"},
		},
		{
			name: "structured wins over text",
			result: &mcp.CallToolResult{
				StructuredContent: map[string]any{"id": 1, "name": "structured"},
				Content:           []mcp.Content{&mcp.TextContent{Text: `{"id":2,"name":"text"}`}},
			},
			want: answer{ID: 1, Name: "structured"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var decoded answer
			if err := decodeResult(testCase.result, &decoded); err != nil {
				t.Fatalf("decodeResult() error = %v", err)
			}
			if decoded != testCase.want {
				t.Errorf("decoded %+v, want %+v", decoded, testCase.want)
			}
		})
	}
}

// TestDecodeResult_NothingToDecode_IsReported checks that an answer carrying
// neither shape fails rather than leaving the test with a zero value.
func TestDecodeResult_NothingToDecode_IsReported(t *testing.T) {
	cases := []struct {
		name   string
		result *mcp.CallToolResult
	}{
		{name: "no result", result: nil},
		{name: "no content", result: &mcp.CallToolResult{}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var decoded map[string]any
			if err := decodeResult(testCase.result, &decoded); err == nil {
				t.Fatal("decodeResult() accepted a result with nothing in it")
			}
		})
	}
}

// TestResolveCallOptions_DefaultsAndOverrides pins what a call is when nobody
// says otherwise, and what each option changes.
func TestResolveCallOptions_DefaultsAndOverrides(t *testing.T) {
	defaults := resolveCallOptions(nil)
	if defaults.purpose != PurposeTest {
		t.Errorf("purpose = %q, want %q", defaults.purpose, PurposeTest)
	}
	if !defaults.confirm {
		t.Error("a destructive call is unconfirmed by default, and the server then fails closed on every one of them")
	}

	overridden := resolveCallOptions([]CallOption{For(PurposeCleanup), WithoutConfirmation(), Within(time.Second)})
	if overridden.purpose != PurposeCleanup {
		t.Errorf("purpose = %q, want %q", overridden.purpose, PurposeCleanup)
	}
	if overridden.confirm {
		t.Error("WithoutConfirmation() left the confirmation on")
	}
	if overridden.timeout != time.Second {
		t.Errorf("timeout = %s, want 1s", overridden.timeout)
	}
}

// TestCallOptions_Base_PrefersTheCallersContext pins which context a call runs
// under. A cleanup sweeps under a context of its own, bounded by the cleanup
// budget, and a call that fell back to the Env's would be bounded by nothing:
// the Env's is still live when the sweep runs and carries no deadline, so one
// cleanup that hangs would spend the whole budget unnoticed.
func TestCallOptions_Base_PrefersTheCallersContext(t *testing.T) {
	env := context.WithValue(t.Context(), testContextKey{}, "env")
	sweep := context.WithValue(t.Context(), testContextKey{}, "sweep")

	if got := resolveCallOptions(nil).base(env).Value(testContextKey{}); got != "env" {
		t.Errorf("a call with no under() runs under %v, want the Env's context", got)
	}
	if got := resolveCallOptions([]CallOption{under(sweep)}).base(env).Value(testContextKey{}); got != "sweep" {
		t.Errorf("a call with under() runs under %v, want the caller's context", got)
	}
}

// testContextKey distinguishes the two contexts the base test hands around.
type testContextKey struct{}

// TestCallOptions_Under_DeadlineReachesTheCall checks that the context a
// cleanup passes carries its deadline through, which is the whole point of
// the option: the budget has to bound one call and not only the gaps between
// them.
func TestCallOptions_Under_DeadlineReachesTheCall(t *testing.T) {
	budgeted, cancel := context.WithTimeout(t.Context(), time.Hour)
	defer cancel()

	base := resolveCallOptions([]CallOption{under(budgeted)}).base(t.Context())
	if _, ok := base.Deadline(); !ok {
		t.Error("the context a call runs under carries no deadline, so the cleanup budget bounds no call")
	}
}

// TestUndoOptions_BindsTheCleanupAndItsContextLast checks what Undo adds to a
// call: the cleanup purpose and the ledger's context, both after the caller's
// own options so that neither can be overridden, while an option the caller
// did pass still reaches the call.
func TestUndoOptions_BindsTheCleanupAndItsContextLast(t *testing.T) {
	sweep := context.WithValue(t.Context(), testContextKey{}, "sweep")
	other := context.WithValue(t.Context(), testContextKey{}, "other")

	resolved := resolveCallOptions(undoOptions(sweep, []CallOption{
		For(PurposeTest), under(other), Within(time.Minute),
	}))
	if resolved.purpose != PurposeCleanup {
		t.Errorf("purpose = %q, want %q: a cleanup call is a cleanup whatever the caller says", resolved.purpose, PurposeCleanup)
	}
	if got := resolved.base(t.Context()).Value(testContextKey{}); got != "sweep" {
		t.Errorf("the call runs under %v, want the ledger's context", got)
	}
	if resolved.timeout != time.Minute {
		t.Errorf("timeout = %v, want the caller's own option to reach the call", resolved.timeout)
	}
}

// TestCallLabel_NamesThePurposeWhenItIsNotATestCall checks that a failure
// inside a cleanup says so, since a cleanup failing reads very differently
// from the test body failing.
func TestCallLabel_NamesThePurposeWhenItIsNotATestCall(t *testing.T) {
	cases := []struct {
		name    string
		purpose Purpose
		want    string
	}{
		{name: "test", purpose: PurposeTest, want: "issue.delete"},
		{name: "cleanup", purpose: PurposeCleanup, want: "issue.delete (cleanup)"},
		{name: "sweep", purpose: PurposeSweep, want: "issue.delete (sweep)"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			label := callLabel("issue.delete", callOptions{purpose: testCase.purpose})
			if label != testCase.want {
				t.Errorf("callLabel() = %q, want %q", label, testCase.want)
			}
		})
	}
}

// TestActionTierCeiling_FollowsThePackagesRequirement pins the ceiling a call
// is checked against.
//
// A package that declared no license runs Free actions only, whatever the
// instance turns out to be; a licensed package runs up to whatever the
// instance is licensed for.
func TestActionTierCeiling_FollowsThePackagesRequirement(t *testing.T) {
	cases := []struct {
		name        string
		requirement Requirement
		tier        edition.Tier
		want        edition.Tier
	}{
		{name: "any on a licensed instance", requirement: Any, tier: edition.Ultimate, want: edition.Free},
		{name: "free", requirement: Free, tier: edition.Free, want: edition.Free},
		{name: "licensed premium", requirement: Licensed, tier: edition.Premium, want: edition.Premium},
		{name: "licensed ultimate", requirement: Licensed, tier: edition.Ultimate, want: edition.Ultimate},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			inst := &instance{requirement: testCase.requirement, facts: runtimeFacts{Tier: testCase.tier}}
			if ceiling := inst.actionTierCeiling(); ceiling != testCase.want {
				t.Errorf("actionTierCeiling() = %s, want %s", ceiling, testCase.want)
			}
		})
	}
}

// TestFirstLines_TruncatesAndSaysSo checks that a server's answer can be
// quoted in a failure without burying the assertion that failed.
func TestFirstLines_TruncatesAndSaysSo(t *testing.T) {
	short := firstLines("one\ntwo", 6)
	if short != "one\ntwo" {
		t.Errorf("firstLines() = %q, want the whole text", short)
	}

	long := firstLines(strings.Repeat("line\n", 20), 3)
	if strings.Count(long, "\n") > 3 {
		t.Errorf("firstLines() kept %d lines, want 3 plus the note", strings.Count(long, "\n"))
	}
	if !strings.Contains(long, "more lines") {
		t.Errorf("firstLines() truncated without saying so: %q", long)
	}
}

// TestIsTransportError_OnlyTheDroppedConnections checks which errors are read
// as the connection having gone away.
func TestIsTransportError_OnlyTheDroppedConnections(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "eof", err: errors.New("unexpected EOF"), want: true},
		{name: "reset", err: errors.New("read tcp: connection reset by peer"), want: true},
		{name: "broken pipe", err: errors.New("write: broken pipe"), want: true},
		{name: "refused", err: errors.New("dial tcp: connection refused"), want: true},
		{name: "closed file", err: errors.New("file already closed"), want: true},
		{name: "method not found", err: errors.New("method not found"), want: false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := isTransportError(testCase.err); got != testCase.want {
				t.Errorf("isTransportError(%v) = %t, want %t", testCase.err, got, testCase.want)
			}
		})
	}
}

// TestWithheldAnswer_AcceptsTheThreeShapesASurfaceDeclinesIn pins what
// Withheld accepts, which is one answer per surface and nothing else.
//
// The dispatchers refuse an action they have no route for as unknown, the
// dynamic one and a meta tool's group with the withheld wording that
// classifies the same way, and the individual surface answers a JSON-RPC
// error for a tool it never registered. The SDK's refusal of a meta call's
// action as outside the tool's enum is accepted for an action the operator
// excluded by name and for no other (issue 1282). A GitLab 404 or a
// confirmation refusal is a different answer: the action was served, so
// nothing was withheld.
func TestWithheldAnswer_AcceptsTheThreeShapesASurfaceDeclinesIn(t *testing.T) {
	enumRefusal := classify(errorResult(`validating "arguments": validating root: validating /properties/action: enum: create does not equal any of: [get list]`), nil)
	cases := []struct {
		name     string
		answer   callResult
		excluded bool
		want     bool
	}{
		{
			name:   "unknown action from a dispatcher",
			answer: classify(errorResult(`gitlab_issue: unknown action "create". Valid actions: get, list`), nil),
			want:   true,
		},
		{
			name:   "withheld with a reason from the dynamic dispatcher",
			answer: classify(errorResult(`gitlab_execute_action: action "issue.create" exists but is not available: this deployment is configured to withhold it`), nil),
			want:   true,
		},
		{
			name:   "withheld with a reason from a meta tool's group",
			answer: classify(errorResult(`gitlab_issue: action "create" exists but is not available: this deployment is configured to withhold it`), nil),
			want:   true,
		},
		{
			name:   "absent from Community Edition",
			answer: classify(errorResult(`gitlab_execute_action: action "admin.license_get" is not available: it needs GitLab Enterprise Edition, and this GitLab is Community Edition, which does not have it`), nil),
			want:   true,
		},
		{
			name:   "unregistered tool on the individual surface",
			answer: classify(nil, errors.New(`unknown tool "gitlab_issue_create"`)),
			want:   true,
		},
		{
			name:     "an excluded action refused by the meta tool's schema",
			answer:   enumRefusal,
			excluded: true,
			want:     true,
		},
		{
			name:   "any other withheld action refused by the meta tool's schema",
			answer: enumRefusal,
			want:   false,
		},
		{
			name:     "an excluded action's parameter refused by the schema",
			answer:   classify(errorResult(`validating "arguments": validating root: validating /properties/params/properties/project_id: type mismatch`), nil),
			excluded: true,
			want:     false,
		},
		{
			name:   "a parameter refused by the schema",
			answer: classify(errorResult(`validating "arguments": validating root: validating /properties/params/properties/project_id: type mismatch`), nil),
			want:   false,
		},
		{
			name:   "another protocol error",
			answer: classify(nil, errors.New("invalid params: missing arguments")),
			want:   false,
		},
		{
			name:   "a refused confirmation",
			answer: classify(errorResult("Confirm gitlab_project_delete? Re-send with confirm=true only after the user explicitly approves this operation."), nil),
			want:   false,
		},
		{
			name:   "a GitLab not found",
			answer: classify(errorResult("get issue: 404 Not Found"), nil),
			want:   false,
		},
		{
			name:   "success",
			answer: classify(&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil),
			want:   false,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := withheldAnswer(testCase.answer, testCase.excluded); got != testCase.want {
				t.Errorf("withheldAnswer(excluded=%t) = %t, want %t for %s", testCase.excluded, got, testCase.want, testCase.answer.describe())
			}
		})
	}
}

// TestCallResultSaid_PrefersTheTextAndFallsBackToTheError checks that the
// words Withheld hands back are the server's: the result text when there is
// one, and the JSON-RPC error's message when the refusal never became a tool
// result, which is the only text an unregistered tool is refused with.
func TestCallResultSaid_PrefersTheTextAndFallsBackToTheError(t *testing.T) {
	cases := []struct {
		name   string
		answer callResult
		want   string
	}{
		{name: "text", answer: callResult{text: "unknown action", err: errors.New("ignored")}, want: "unknown action"},
		{name: "error only", answer: callResult{err: errors.New(`unknown tool "x"`)}, want: `unknown tool "x"`},
		{name: "nothing", answer: callResult{}, want: ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.answer.said(); got != testCase.want {
				t.Errorf("said() = %q, want %q", got, testCase.want)
			}
		})
	}
}

// TestClassify_FineGrainedRefusal_IsItsOwnClassOnBothPhases holds the two
// sentences the server refuses a fine-grained token's call with to the class
// the server counts it under, fine_grained, and to a withholding [Withheld]
// accepts.
//
// The sentences are the server's own, built by the binary's authority over
// the table it carries rather than written down here: one from an authority
// whose grant was never read (phase A), for an action no fine-grained token
// can run, and one from an authority holding an empty grant at the recorded
// release (phase B), for an action the grant does not reach. The first opens
// with the words the dynamic dispatcher's scope refusal opens with too, which
// is why it is read before them; read after, it was filed as unknown_action.
func TestClassify_FineGrainedRefusal_IsItsOwnClassOnBothPhases(t *testing.T) {
	phaseA := actiongrants.Build(true, finegrained.Reading{Fallback: finegrained.FallbackGrantUnreadable})
	phaseB := actiongrants.Build(true, finegrained.Reading{Grant: finegrained.Grant{Scopes: []finegrained.Scope{}}, Version: actiongrants.Table().Version})
	if phaseB.Phase() != finegrained.PhaseGranted {
		t.Fatalf("an empty grant at the recorded release was judged in phase %s, so no phase B sentence can be built", phaseB.Phase())
	}
	cases := []struct {
		name      string
		authority *finegrained.Authority
		action    string
	}{
		{name: "phase A, an action no fine-grained token runs", authority: phaseA, action: "security_finding.list"},
		{name: "phase B, an action the grant does not reach", authority: phaseB, action: "issue.create"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.authority.WithheldText(tc.action, tc.authority.Decide(tc.action))
			if text == "" {
				t.Fatalf("the authority words no refusal for %s", tc.action)
			}
			answer := classify(errorResult(text), nil)
			if answer.failure != failureFineGrained {
				t.Errorf("classified as %s, want %s: %s", answer.failure, failureFineGrained, text)
			}
			if answer.outcome != e2ecalls.RefusedOutcome(toolutil.RefusalFineGrained) {
				t.Errorf("outcome = %q, want the server's own reason", answer.outcome)
			}
			if !withheldAnswer(answer, false) {
				t.Error("Withheld does not accept the refusal a fine-grained session is declined with")
			}
		})
	}
}
