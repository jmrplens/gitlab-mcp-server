// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// hook_guard_test.go holds the three calls that change a group webhook to
// the confirmation they owe: none for a call that neither redirects the hook
// nor replaces a secret, and one, before anything is written, for a call
// that does.
package groups

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// storedGroupHook is a webhook with an address, one URL variable and one
// custom header beside an entry GitLab sent as null, so each way of
// redirecting it or replacing a secret has something to change.
const storedGroupHook = `{"id":7,"url":"https://old.example/hooks/abc","group_id":10,` +
	`"url_variables":[{"key":"tenant"}],"custom_headers":[null,{"key":"Authorization"}]}`

// groupHookCalls counts what the fake GitLab was sent for the hook, by kind.
type groupHookCalls struct {
	reads  atomic.Int64
	writes atomic.Int64
}

// groupHookClient answers every route under the group's hook 7 and counts
// what it was sent: GET with readStatus and readBody, the hook the guard
// compares the call with, and any other method with the hook as written.
func groupHookClient(t *testing.T, calls *groupHookCalls, readStatus int, readBody string) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v4/groups/10/hooks/7") {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			calls.reads.Add(1)
			testutil.RespondJSON(w, readStatus, readBody)
			return
		}
		calls.writes.Add(1)
		testutil.RespondJSON(w, http.StatusOK, storedGroupHook)
	}))
}

// groupHookRefusal is the refusal a call on hook 7 of group 10 is answered
// with when nobody can be asked: the question, naming what the call does,
// and the way to proceed.
func groupHookRefusal(op, changes string) string {
	return op + ": Change where webhook 7 in group `10` delivers, or a secret it sends? This call " + changes + "." +
		" Re-send the same call with confirm=true once the user has approved it"
}

// groupHookCase is one call of the three handlers with what the guard is
// expected to make of it against [storedGroupHook]: the changes it asks
// about, or none when the call goes out unasked, and whether it reads the
// hook to decide.
type groupHookCase struct {
	name  string
	call  func(context.Context, *gitlabclient.Client) error
	op    string
	reads int64
	want  string
}

// groupHookCases are the calls the guard is walked through.
func groupHookCases() []groupHookCase {
	edit := func(input HookInput) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			_, err := EditHook(ctx, client, EditHookInput{GroupID: "10", HookID: 7, HookInput: input})
			return err
		}
	}
	header := func(key string) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			return SetHookCustomHeader(ctx, client, SetHookCustomHeaderInput{GroupID: "10", HookID: 7, Key: key, Value: "v"})
		}
	}
	variable := func(key string) func(context.Context, *gitlabclient.Client) error {
		return func(ctx context.Context, client *gitlabclient.Client) error {
			return SetHookURLVariable(ctx, client, SetHookURLVariableInput{GroupID: "10", HookID: 7, Key: key, Value: "v"})
		}
	}
	return []groupHookCase{
		{name: "an edit of events alone", call: edit(HookInput{PushEvents: new(false)})},
		{name: "an edit that resends the address the hook has", call: edit(HookInput{URL: "https://old.example/hooks/abc"}), reads: 1},
		{
			name: "an edit that sends another address", call: edit(HookInput{URL: "https://new.example/hooks/xyz?token=secret"}),
			op: "EditHook", reads: 1, want: "points it at `https[:]//new.example/...` instead of `https[:]//old.example/...`",
		},
		{
			name: "an edit that sends both tokens", call: edit(HookInput{Token: new("t"), SigningToken: "s"}), op: "EditHook",
			want: "replaces its token, which cannot be read back and replaces its signing_token, which cannot be read back",
		},
		{
			name: "an edit that sends an empty token", call: edit(HookInput{Token: new("")}), op: "EditHook",
			want: "removes its token, which cannot be read back, so its deliveries stop carrying one",
		},
		{
			name: "an edit that sends keys the hook lacks",
			call: edit(HookInput{
				URLVariables:  []HookURLVariableInput{{Key: "region", Value: "v"}},
				CustomHeaders: []HookCustomHeaderInput{{Key: "X-Fresh", Value: "v"}},
			}),
			reads: 1,
		},
		{
			name: "an edit that sends keys the hook has",
			call: edit(HookInput{
				URLVariables:  []HookURLVariableInput{{Key: "tenant", Value: "v"}},
				CustomHeaders: []HookCustomHeaderInput{{Key: "Authorization", Value: "v"}},
			}),
			op: "EditHook", reads: 1,
			want: "replaces the url_variables entry `tenant`, whose current value cannot be read back" +
				" and replaces the custom_headers entry `Authorization`, whose current value cannot be read back",
		},
		{name: "a custom header the hook lacks", call: header("X-Fresh"), reads: 1},
		{
			name: "a custom header the hook has", call: header("Authorization"), op: "groupSetHookCustomHeader", reads: 1,
			want: "replaces the custom_headers entry `Authorization`, whose current value cannot be read back",
		},
		{name: "a URL variable the hook lacks", call: variable("region"), reads: 1},
		{
			name: "a URL variable the hook has", call: variable("tenant"), op: "groupSetHookURLVariable", reads: 1,
			want: "replaces the url_variables entry `tenant`, whose current value cannot be read back",
		},
	}
}

// TestGroupHookGuard_AsksOnlyForACallThatRedirectsOrReplacesASecret walks
// the calls of [groupHookCases] with nobody to ask. A call that changes
// neither the address nor a value the hook holds is written, after one read
// when only the hook can say so and without one otherwise. A call that does
// is refused with the question, word for word, before any write.
func TestGroupHookGuard_AsksOnlyForACallThatRedirectsOrReplacesASecret(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	for _, tt := range groupHookCases() {
		t.Run(tt.name, func(t *testing.T) {
			var calls groupHookCalls
			client := groupHookClient(t, &calls, http.StatusOK, storedGroupHook)

			err := tt.call(t.Context(), client)
			wantWrites := int64(1)
			if tt.want != "" {
				wantWrites = 0
				if want := groupHookRefusal(tt.op, tt.want); err == nil || err.Error() != want {
					t.Errorf("refusal =\n%v\nwant\n%q", err, want)
				}
			} else if err != nil {
				t.Errorf("error = %v, want the call to go out unasked", err)
			}
			if reads, writes := calls.reads.Load(), calls.writes.Load(); reads != tt.reads || writes != wantWrites {
				t.Errorf("GitLab was sent %d read(s) and %d write(s), want %d and %d", reads, writes, tt.reads, wantWrites)
			}
		})
	}
}

// TestGroupHookGuard_AConfirmedCall_IsWrittenWithoutARead is the way
// through: with confirm=true on the call, or with confirmation switched off
// for the server, every call of [groupHookCases] is written and the hook is
// not read, since nobody is going to be asked what it changes.
func TestGroupHookGuard_AConfirmedCall_IsWrittenWithoutARead(t *testing.T) {
	confirmed := map[string]struct {
		arguments string
		yolo      string
	}{
		"confirm on the call":     {arguments: `{"action":"hook_edit","params":{"group_id":"10","hook_id":7,"confirm":true}}`},
		"confirmation turned off": {arguments: `{"group_id":"10","hook_id":7}`, yolo: "true"},
	}
	for how, way := range confirmed {
		for _, tt := range groupHookCases() {
			t.Run(how+"/"+tt.name, func(t *testing.T) {
				t.Setenv("GITLAB_MCP_YOLO_MODE", way.yolo)
				t.Setenv("AUTOPILOT", "")
				var calls groupHookCalls
				client := groupHookClient(t, &calls, http.StatusOK, storedGroupHook)
				ctx := toolutil.ContextWithRequest(t.Context(), &mcp.CallToolRequest{
					Params: &mcp.CallToolParamsRaw{Name: "gitlab_group", Arguments: json.RawMessage(way.arguments)},
				})

				if err := tt.call(ctx, client); err != nil {
					t.Errorf("error = %v, want the confirmed call to be written", err)
				}
				if reads, writes := calls.reads.Load(), calls.writes.Load(); reads != 0 || writes != 1 {
					t.Errorf("GitLab was sent %d read(s) and %d write(s), want 0 and 1", reads, writes)
				}
			})
		}
	}
}

// TestGroupHookGuard_AHookThatCannotBeRead_IsAskedAbout pins what the read
// answering anything but the hook does. A hook that does not exist has
// nothing to redirect, so the call goes on to GitLab's own refusal. Any other
// failure names the key the call sends as unread, and nothing is written: a
// guard that cannot see the hook does not assume the call is harmless.
func TestGroupHookGuard_AHookThatCannotBeRead_IsAskedAbout(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	tests := []struct {
		name   string
		status int
		asked  bool
	}{
		{name: "a hook that does not exist", status: http.StatusNotFound},
		{name: "a read GitLab refuses", status: http.StatusForbidden, asked: true},
		{name: "a read GitLab fails", status: http.StatusInternalServerError, asked: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls groupHookCalls
			client := groupHookClient(t, &calls, tt.status, `{"message":"refused"}`)

			err := SetHookURLVariable(t.Context(), client, SetHookURLVariableInput{GroupID: "10", HookID: 7, Key: "region", Value: "v"})
			want := groupHookRefusal("groupSetHookURLVariable", "may replace the url_variables entry `region` (the webhook could not be read)")
			wantWrites := int64(1)
			if tt.asked {
				wantWrites = 0
				if err == nil || err.Error() != want {
					t.Errorf("refusal =\n%v\nwant\n%q", err, want)
				}
			} else if err != nil {
				t.Errorf("error = %v, want the call to go on to the write", err)
			}
			if reads, writes := calls.reads.Load(), calls.writes.Load(); reads != 1 || writes != wantWrites {
				t.Errorf("GitLab was sent %d read(s) and %d write(s), want 1 and %d", reads, writes, wantWrites)
			}
		})
	}
}

// TestHooks_PairWithoutItsKeyOrValue_IsRefusedBeforeAnyRequest calls the add
// and the edit with a URL variable or a custom header that lacks one half,
// decoded as the dynamic surface decodes it, where nothing but the handler
// holds an entry to the members its schema requires. The refusal names the
// entry and the member, and neither the write nor the read the edit makes
// before it asks is sent.
func TestHooks_PairWithoutItsKeyOrValue_IsRefusedBeforeAnyRequest(t *testing.T) {
	whole := map[string]any{"key": "X-A", "value": "v"}
	refusals := []struct {
		name   string
		params map[string]any
		want   string
	}{
		{"header without a value", map[string]any{"custom_headers": []any{whole, map[string]any{"key": "X-B"}}}, "custom_headers[1].value is required"},
		{"header without a key", map[string]any{"custom_headers": []any{map[string]any{"value": "v"}}}, "custom_headers[0].key is required"},
		{"variable without a value", map[string]any{"url_variables": []any{map[string]any{"key": "tenant"}}}, "url_variables[0].value is required"},
		{"variable without a key", map[string]any{"url_variables": []any{map[string]any{"value": "v"}}}, "url_variables[0].key is required"},
	}
	specs := map[string]toolutil.ActionFunc{}
	var requests atomic.Int64
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		testutil.RespondJSON(w, http.StatusOK, storedGroupHook)
	}))
	for _, spec := range ActionSpecs(client) {
		specs[spec.Name] = spec.Route.Handler
	}
	for _, action := range []string{"hook_add", "hook_edit"} {
		for _, tc := range refusals {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				requests.Store(0)
				params := map[string]any{"group_id": "10", "url": "https://new.example/hook"}
				if action == "hook_edit" {
					params["hook_id"] = 7
				}
				maps.Copy(params, tc.params)
				if _, err := specs[action](t.Context(), params); err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("error = %v, want one naming %q", err, tc.want)
				}
				if got := requests.Load(); got != 0 {
					t.Errorf("GitLab was sent %d request(s), want none", got)
				}
			})
		}
	}
}

// TestEditHook_Token_TellsAnEmptyOneFromLeftOut holds the token of an edit to
// the three things a caller can say. An empty one removes it, and dropping it
// answered success with the old token still sent on every delivery.
func TestEditHook_Token_TellsAnEmptyOneFromLeftOut(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	testutil.AssertPresence(t, map[string]any{"group_id": "10", "hook_id": 7, "push_events": true}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"token": ""}},
		{Name: "removed", Params: map[string]any{"token": ""}, Want: map[string]string{"token": `""`}},
		{Name: "replaced", Params: map[string]any{"token": "t"}, Want: map[string]string{"token": `"t"`}},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[EditHookInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, storedGroupHook, storedGroupHook)
		if _, err = EditHook(t.Context(), client, input); err != nil {
			t.Fatalf("EditHook() error: %v", err)
		}
		return recorder.Member
	})
}

// TestGroupHookGuard_TheRead_CarriesTheCallersContext proves the guard's
// read is sent with the caller's context, so an abandoned call cancels it,
// and that a call abandoned during the read is answered with the context's
// error rather than with a question nobody is there to answer.
func TestGroupHookGuard_TheRead_CarriesTheCallersContext(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, storedGroupHook)
	})

	_, err := EditHook(ctx, client, EditHookInput{GroupID: "10", HookID: 7, URL: "https://new.example"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("EditHook() error = %v, want context.Canceled", err)
	}
}
