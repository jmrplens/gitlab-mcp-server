// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_filters_test.go drives the event and namespace filters of both
// scopes against a fake GitLab: what each call sends, what it publishes, and
// every way GitLab has of not doing it.

package auditevents

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// streamFilterCall is one filter action: the mutation it sends, and how it is
// called with a destination or a filter ID.
type streamFilterCall struct {
	name  string
	scope string
	root  string
	hint  string
	// model is what the ID the action takes is the global ID of, and param
	// the parameter that takes it.
	model string
	param string
	// object names the member of GitLab's payload an action publishes, and is
	// empty for one that only says it is done.
	object string
	run    func(ctx context.Context, c *gitlabclient.Client, id string, types []string) (any, error)
}

// withTypes adapts the actions that take event types.
func withTypes[O any](call func(context.Context, *gitlabclient.Client, StreamEventFiltersInput) (O, error)) func(context.Context, *gitlabclient.Client, string, []string) (any, error) {
	return func(ctx context.Context, c *gitlabclient.Client, id string, types []string) (any, error) {
		return call(ctx, c, StreamEventFiltersInput{DestinationID: toolutil.StringOrInt(id), EventTypeFilters: types})
	}
}

// withNamespace adapts the actions that add a namespace filter.
func withNamespace(call func(context.Context, *gitlabclient.Client, StreamNamespaceFilterCreateInput) (StreamNamespaceFilterOutput, error)) func(context.Context, *gitlabclient.Client, string, []string) (any, error) {
	return func(ctx context.Context, c *gitlabclient.Client, id string, _ []string) (any, error) {
		return call(ctx, c, StreamNamespaceFilterCreateInput{DestinationID: toolutil.StringOrInt(id), NamespacePath: " acme/app "})
	}
}

// withFilter adapts the actions that delete a namespace filter.
func withFilter(call func(context.Context, *gitlabclient.Client, StreamNamespaceFilterDeleteInput) (toolutil.DeleteOutput, error)) func(context.Context, *gitlabclient.Client, string, []string) (any, error) {
	return func(ctx context.Context, c *gitlabclient.Client, id string, _ []string) (any, error) {
		return call(ctx, c, StreamNamespaceFilterDeleteInput{NamespaceFilterID: toolutil.StringOrInt(id)})
	}
}

// streamFilterCalls are the twelve filter actions.
func streamFilterCalls() []streamFilterCall {
	const destination, filter = "destination_id", "namespace_filter_id"
	group := func(name, root, object string, run func(context.Context, *gitlabclient.Client, string, []string) (any, error)) streamFilterCall {
		return streamFilterCall{name: name + "_group", scope: "group", root: root, hint: streamGroupHint, model: streamGroupDestinationType, param: destination, object: object, run: run}
	}
	instance := func(name, root, object string, run func(context.Context, *gitlabclient.Client, string, []string) (any, error)) streamFilterCall {
		return streamFilterCall{name: name + "_instance", scope: "instance", root: root, hint: streamInstanceHint, model: streamInstanceDestinationType, param: destination, object: object, run: run}
	}
	deleteGroup := group("stream_namespace_filter_delete", "auditEventsGroupDestinationNamespaceFilterDelete", "", withFilter(StreamNamespaceFilterDeleteGroup))
	deleteGroup.model, deleteGroup.param = streamGroupNamespaceFilterType, filter
	deleteInstance := instance("stream_namespace_filter_delete", "auditEventsInstanceDestinationNamespaceFilterDelete", "", withFilter(StreamNamespaceFilterDeleteInstance))
	deleteInstance.model, deleteInstance.param = streamInstanceNamespaceFilterType, filter
	return []streamFilterCall{
		group("stream_event_allow_add", "auditEventsGroupDestinationEventsAdd", "eventTypeFilters", withTypes(StreamEventAllowAddGroup)),
		group("stream_event_allow_remove", "auditEventsGroupDestinationEventsDelete", "", withTypes(StreamEventAllowRemoveGroup)),
		group("stream_event_deny_add", "auditEventsGroupDestinationDenylistEventsAdd", "eventTypeFilters", withTypes(StreamEventDenyAddGroup)),
		group("stream_event_deny_remove", "auditEventsGroupDestinationDenylistEventsDelete", "", withTypes(StreamEventDenyRemoveGroup)),
		group("stream_namespace_filter_create", "auditEventsGroupDestinationNamespaceFilterCreate", "namespaceFilter", withNamespace(StreamNamespaceFilterCreateGroup)),
		deleteGroup,
		instance("stream_event_allow_add", "auditEventsInstanceDestinationEventsAdd", "eventTypeFilters", withTypes(StreamEventAllowAddInstance)),
		instance("stream_event_allow_remove", "auditEventsInstanceDestinationEventsDelete", "", withTypes(StreamEventAllowRemoveInstance)),
		instance("stream_event_deny_add", "auditEventsInstanceDestinationDenylistEventsAdd", "eventTypeFilters", withTypes(StreamEventDenyAddInstance)),
		instance("stream_event_deny_remove", "auditEventsInstanceDestinationDenylistEventsDelete", "", withTypes(StreamEventDenyRemoveInstance)),
		instance("stream_namespace_filter_create", "auditEventsInstanceDestinationNamespaceFilterCreate", "namespaceFilter", withNamespace(StreamNamespaceFilterCreateInstance)),
		deleteInstance,
	}
}

// gid is the global ID n of what the action takes.
func (c streamFilterCall) gid(n int) string { return fmt.Sprintf("gid://gitlab/%s/%d", c.model, n) }

// filterGID is the global ID of namespace filter 9 of the action's scope.
func (c streamFilterCall) filterGID() string { return streamFilterGID(c.scope) }

// streamFilterGID is the global ID of namespace filter 9 of scope, group or
// instance, which name and number theirs apart.
func streamFilterGID(scope string) string {
	if scope == "instance" {
		return "gid://gitlab/" + streamInstanceNamespaceFilterType + "/9"
	}
	return "gid://gitlab/" + streamGroupNamespaceFilterType + "/9"
}

// takesTypes tells the actions that take a list of event types.
func (c streamFilterCall) takesTypes() bool { return strings.Contains(c.name, "_event_") }

// answer is GitLab's payload for the action, with its reasons and, for one
// that publishes an object, the object.
func (c streamFilterCall) answer(object string, reasons ...string) string {
	member := ""
	if c.object != "" {
		member = fmt.Sprintf(`,%q:%s`, c.object, object)
	}
	return data(fmt.Sprintf(`{%q:{"errors":%s%s}}`, c.root, asJSON(append([]string{}, reasons...)), member))
}

// written is the object GitLab answers for a call it made.
func (c streamFilterCall) written() string {
	if c.object == "namespaceFilter" {
		return fmt.Sprintf(`{"id":%q,"namespace":{"id":"gid://gitlab/Group/4","fullPath":"acme/app"}}`, c.filterGID())
	}
	return `["group_created","project_created"]`
}

// client is a GitLab that answers the action's mutation with body, and keeps
// the variables it was last sent in sent.
func (c streamFilterCall) client(t *testing.T, body string, sent *atomic.Value) *gitlabclient.Client {
	t.Helper()
	return testutil.NewTestClient(t, testutil.GraphQLHandler(map[string]http.HandlerFunc{
		c.root + "(": func(w http.ResponseWriter, r *http.Request) {
			vars, err := testutil.ParseGraphQLVariables(r)
			if err != nil {
				t.Errorf("variables: %v", err)
			}
			sent.Store(vars)
			testutil.RespondJSON(w, http.StatusOK, body)
		},
	}))
}

// wantPublished is what the action publishes for the answer written gives.
func (c streamFilterCall) wantPublished() any {
	switch {
	case c.object == "namespaceFilter":
		return StreamNamespaceFilterOutput{DestinationID: 5, DestinationGID: c.gid(5), Filter: StreamNamespaceFilter{
			ID: 9, GID: c.filterGID(),
			Namespace: StreamNamespace{ID: 4, GID: "gid://gitlab/Group/4", FullPath: "acme/app"},
		}}
	case c.object != "" && strings.Contains(c.name, "_deny_"):
		return StreamEventFiltersOutput{DestinationID: 5, DestinationGID: c.gid(5), List: "deny", EventTypeFilters: []string{"group_created", "project_created"}}
	case c.object != "":
		return StreamEventFiltersOutput{DestinationID: 5, DestinationGID: c.gid(5), List: "allow", EventTypeFilters: []string{"group_created", "project_created"}}
	case strings.Contains(c.name, "_allow_"):
		return toolutil.DeleteOutput{Status: "success", Message: "Took project_created, member_created off the allowlist of audit event streaming destination 5 of the " + c.scope + ". While the allowlist is empty the destination is sent every type that is not on its denylist."}
	case strings.Contains(c.name, "_deny_"):
		return toolutil.DeleteOutput{Status: "success", Message: "Took project_created, member_created off the denylist of audit event streaming destination 5 of the " + c.scope + ". The destination is sent them again, unless its allowlist has other types."}
	default:
		return toolutil.DeleteOutput{Status: "success", Message: "Deleted namespace filter 5 of an audit event streaming destination of the " + c.scope + ". A destination with no namespace filter left is sent the events of every group and project of its scope."}
	}
}

// TestStreamFilters_SendWhatWasGivenAndPublishTheAnswer runs every filter
// action by the number and by the global ID of what it is on.
func TestStreamFilters_SendWhatWasGivenAndPublishTheAnswer(t *testing.T) {
	for _, call := range streamFilterCalls() {
		for _, id := range []string{"5", call.gid(5)} {
			t.Run(call.name+"/"+id, func(t *testing.T) {
				var sent atomic.Value
				got, err := call.run(t.Context(), call.client(t, call.answer(call.written()), &sent), id, []string{"project_created", "member_created"})
				if err != nil || !reflect.DeepEqual(got, call.wantPublished()) {
					t.Errorf("published %+v, %v, want\n%+v", got, err, call.wantPublished())
				}
				want := map[string]any{"destinationId": call.gid(5)}
				switch {
				case call.param == "namespace_filter_id":
					want = map[string]any{"namespaceFilterId": call.gid(5)}
				case call.takesTypes():
					want["eventTypeFilters"] = []any{"project_created", "member_created"}
				default:
					want["namespacePath"] = "acme/app"
				}
				if !reflect.DeepEqual(sent.Load(), want) {
					t.Errorf("sent %v, want %v", sent.Load(), want)
				}
			})
		}
	}
}

// TestStreamFilters_WhatGitLabRefuses_IsSaid answers every filter action with
// everything GitLab says instead of making it.
func TestStreamFilters_WhatGitLabRefuses_IsSaid(t *testing.T) {
	for _, call := range streamFilterCalls() {
		neither := "neither"
		tests := map[string]struct{ body, want string }{
			"a missing permission": {body: refused(toolutil.GraphQLResourceUnavailable), want: call.hint},
			"a named cause":        {body: refused("namespace_path should be of group or project only."), want: "should be of group or project only"},
			"no payload":           {body: data(`{"` + call.root + `":null}`), want: neither},
			"a reason":             {body: call.answer("null", "with value nope is undefined."), want: "with value nope is undefined."},
		}
		if call.object != "" {
			tests["no object and no reason"] = struct{ body, want string }{body: call.answer("null"), want: "whether it was written is not known"}
		}
		for name, tt := range tests {
			t.Run(call.name+"/"+name, func(t *testing.T) {
				var sent atomic.Value
				got, err := call.run(t.Context(), call.client(t, tt.body, &sent), "5", []string{"nope"})
				assertMentions(t, err, tt.want)
				if !reflect.ValueOf(got).IsZero() {
					t.Errorf("published %+v beside the error", got)
				}
			})
		}
	}
}

// TestStreamFilters_AnUnreachableGitLab_IsAnError sends every filter action
// to a GitLab that answers with a server error.
func TestStreamFilters_AnUnreachableGitLab_IsAnError(t *testing.T) {
	for _, call := range streamFilterCalls() {
		t.Run(call.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusBadRequest, `{"message":"broken"}`)
			}))
			_, err := call.run(t.Context(), client, "5", []string{"project_created"})
			assertMentions(t, err, "audit_event_"+call.name)
		})
	}
}

// TestStreamFilters_AFineGrainedToken_IsToldTheWriteIsUnconfirmed answers the
// actions that publish an object without it, as GitLab does for a token that
// may write and not read, and expects the write not to be called refused.
func TestStreamFilters_AFineGrainedToken_IsToldTheWriteIsUnconfirmed(t *testing.T) {
	for _, call := range streamFilterCalls() {
		if call.object == "" {
			continue
		}
		t.Run(call.name, func(t *testing.T) {
			var sent atomic.Value
			client := call.client(t, call.answer("null"), &sent)
			client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, ""))
			if _, err := call.run(t.Context(), client, "5", []string{"project_created"}); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
				t.Errorf("error = %v, want an unconfirmed write", err)
			}
		})
	}
}

// TestStreamFilters_ANullGitLabExplained_IsAnUnconfirmedWrite answers the
// actions that publish an object without it and with the error GitLab writes
// about the null, as it does for a namespace the caller may not read, after it
// made the write. The caller is told to look before sending it again, and one
// more error of any other kind makes it a refusal.
func TestStreamFilters_ANullGitLabExplained_IsAnUnconfirmedWrite(t *testing.T) {
	grained := finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, "")
	const ran = "it was probably made: list the destinations before sending it again"
	for _, call := range streamFilterCalls() {
		if call.object == "" {
			continue
		}
		for name, tt := range map[string]struct {
			body      string
			authority *finegrained.Authority
			want      string
		}{
			"with a payload":          {body: withErrors(call.answer("null"), nullPropagated), want: ran},
			"with no payload":         {body: withErrors(data(`{"`+call.root+`":null}`), nullPropagated), want: ran},
			"to a fine-grained token": {body: withErrors(call.answer("null"), nullPropagated), authority: grained, want: "the write was probably committed"},
			"beside a refusal":        {body: withErrors(call.answer(call.written()), nullPropagated, "timed out"), want: nullPropagated + "; timed out"},
		} {
			t.Run(call.name+"/"+name, func(t *testing.T) {
				var sent atomic.Value
				client := call.client(t, tt.body, &sent)
				client.SetAuthority(tt.authority)
				got, err := call.run(t.Context(), client, "5", []string{"project_created"})
				assertMentions(t, err, tt.want)
				if errors.Is(err, finegrained.ErrUnconfirmedWrite) != (tt.authority != nil) || !reflect.ValueOf(got).IsZero() {
					t.Errorf("answer = %+v, %v, want no object and an unconfirmed write for a fine-grained token alone", got, err)
				}
			})
		}
	}
}

// TestStreamFilters_CarryTheCallersContext ends the context when the request
// arrives and expects every filter action to end with it.
func TestStreamFilters_CarryTheCallersContext(t *testing.T) {
	for _, call := range streamFilterCalls() {
		t.Run(call.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{"data":{}}`)
			})
			if _, err := call.run(ctx, client, "5", []string{"project_created"}); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v, want the cancellation", err)
			}
		})
	}
}

// TestStreamFilters_AnIDOfAnotherRecord_SendsNothing refuses, by the name of
// the parameter, an ID that is not one of what the action is on.
func TestStreamFilters_AnIDOfAnotherRecord_SendsNothing(t *testing.T) {
	for _, call := range streamFilterCalls() {
		for name, id := range map[string]string{"none": "", "a word": "siem", "another model": "gid://gitlab/Group/5"} {
			t.Run(call.name+"/"+name, func(t *testing.T) {
				_, err := call.run(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), id, []string{"project_created"})
				assertMentions(t, err, call.param)
			})
		}
	}
}

// TestStreamEventFilters_WhatGitLabWouldRefuse_SendNothing refuses a list of
// event types GitLab would refuse whole, and lets through the longest one it
// takes.
func TestStreamEventFilters_WhatGitLabWouldRefuse_SendNothing(t *testing.T) {
	many := func(n int) []string {
		types := make([]string, n)
		for i := range types {
			types[i] = fmt.Sprintf("type_%d", i)
		}
		return types
	}
	longest := strings.Repeat("ñ", 255)
	tests := []struct {
		name  string
		types []string
		want  string
	}{
		{name: "none", want: "event_type_filters needs at least one event type; read their names with audit_event.kind_catalog_list"},
		{name: "an empty list", types: []string{}, want: "event_type_filters needs at least one"},
		{name: "too many", types: many(1001), want: "event_type_filters has 1001 event types, and GitLab takes 1000 in one call"},
		{name: "a blank name", types: []string{"a", " "}, want: "event_type_filters has an empty name in position 2"},
		{name: "a long name", types: []string{longest + "x"}, want: "event_type_filters has a name in position 1 longer than the 255"},
		{name: "the most there can be", types: append(many(999), longest)},
	}
	for _, call := range streamFilterCalls() {
		if !call.takesTypes() {
			continue
		}
		for _, tt := range tests {
			t.Run(call.name+"/"+tt.name, func(t *testing.T) {
				if tt.want == "" {
					var sent atomic.Value
					if _, err := call.run(t.Context(), call.client(t, call.answer(call.written()), &sent), "5", tt.types); err != nil {
						t.Errorf("error = %v, want it sent", err)
					}
					return
				}
				_, err := call.run(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), "5", tt.types)
				assertMentions(t, err, tt.want)
			})
		}
	}
}

// TestStreamEventFilters_ATypeNamedTwice_IsRefusedByTheAddsAlone names one
// type twice: GitLab rolls an add of it back whole, and takes a removal.
func TestStreamEventFilters_ATypeNamedTwice_IsRefusedByTheAddsAlone(t *testing.T) {
	for _, call := range streamFilterCalls() {
		if !call.takesTypes() {
			continue
		}
		t.Run(call.name, func(t *testing.T) {
			var sent atomic.Value
			_, err := call.run(t.Context(), call.client(t, call.answer(call.written()), &sent), "5", []string{"a", "b", "a"})
			if call.object == "" {
				if err != nil {
					t.Errorf("error = %v, want the removal sent", err)
				}
				return
			}
			assertMentions(t, err, `event_type_filters names "a" twice`)
			if sent.Load() != nil {
				t.Errorf("GitLab was sent %v", sent.Load())
			}
		})
	}
}

// TestStreamNamespaceFilterCreate_NoPath_SendsNothing refuses a namespace
// filter with no namespace, which GitLab's schema accepts and its code does
// not.
func TestStreamNamespaceFilterCreate_NoPath_SendsNothing(t *testing.T) {
	for name, create := range map[string]func(context.Context, *gitlabclient.Client, StreamNamespaceFilterCreateInput) (StreamNamespaceFilterOutput, error){
		"group": StreamNamespaceFilterCreateGroup, "instance": StreamNamespaceFilterCreateInstance,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := create(t.Context(), testutil.NewTestClient(t, testutil.ForbiddenHandler(t)), StreamNamespaceFilterCreateInput{DestinationID: "5", NamespacePath: " "})
			assertMentions(t, err, "namespace_path")
		})
	}
}
