// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_destinations_test.go holds the eight destination actions to what
// they send, what they publish and what they never show. The two scopes are
// one model behind two sets of fields, so every case runs on both.

package auditevents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/finegrained"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The credentials the fake GitLab holds and the calls send. None of them may
// appear in an answer, an error or a question, except the generated token in
// the answer of the create that asked for one.
const (
	streamTestToken     = "generated-token-0123"
	streamTestSent      = "sent-token-abcdefgh"
	streamTestHeader    = "Bearer stored-header-value"
	streamTestNewHeader = "Bearer sent-header-value"
	streamTestURL       = "https://user:pass@old.example/hook?token=stored-query-value"
	streamTestShownURL  = "https://REDACTED@old.example/hook?token=REDACTED"
)

// streamSecrets are the values no text may hold.
var streamSecrets = []string{"generated-token", "sent-token", "stored-header-value", "sent-header-value", "stored-query-value", "user:pass"}

// streamScope is one of the two scopes: how its actions are called and what
// they are on the wire.
type streamScope struct {
	name     string
	gidType  string
	hint     string
	listRoot string
	create   string
	update   string
	remove   string
	// extra is what the scope adds to the variables of a create and a list.
	createVars map[string]any
	list       func(context.Context, *gitlabclient.Client, toolutil.GraphQLCursorPaginationInput) (StreamListOutput, error)
	doCreate   func(context.Context, *gitlabclient.Client, StreamCreateFields) (StreamCreateOutput, error)
	doUpdate   func(context.Context, *gitlabclient.Client, StreamUpdateFields) (StreamDestinationOutput, error)
	doDelete   func(context.Context, *gitlabclient.Client, StreamDeleteInput) (toolutil.DeleteOutput, error)
}

// streamScopes are the two scopes.
var streamScopes = []streamScope{
	{
		name: "group", gidType: streamGroupDestinationType, hint: streamGroupHint, listRoot: "group(fullPath",
		create: "groupAuditEventStreamingDestinationsCreate", update: "groupAuditEventStreamingDestinationsUpdate",
		remove: "groupAuditEventStreamingDestinationsDelete", createVars: map[string]any{"groupPath": "acme"},
		list: func(ctx context.Context, c *gitlabclient.Client, page toolutil.GraphQLCursorPaginationInput) (StreamListOutput, error) {
			return StreamListGroup(ctx, c, StreamListGroupInput{GroupPath: " acme ", GraphQLCursorPaginationInput: page})
		},
		doCreate: func(ctx context.Context, c *gitlabclient.Client, f StreamCreateFields) (StreamCreateOutput, error) {
			return StreamCreateGroup(ctx, c, StreamCreateGroupInput{GroupPath: "acme", StreamCreateFields: f})
		},
		doUpdate: func(ctx context.Context, c *gitlabclient.Client, f StreamUpdateFields) (StreamDestinationOutput, error) {
			return StreamUpdateGroup(ctx, c, StreamUpdateGroupInput{GroupPath: "acme", StreamUpdateFields: f})
		},
		doDelete: StreamDeleteGroup,
	},
	{
		name: "instance", gidType: streamInstanceDestinationType, hint: streamInstanceHint, listRoot: "auditEventsInstanceStreamingDestinations",
		create: "instanceAuditEventStreamingDestinationsCreate", update: "instanceAuditEventStreamingDestinationsUpdate",
		remove: "instanceAuditEventStreamingDestinationsDelete", createVars: map[string]any{},
		list: func(ctx context.Context, c *gitlabclient.Client, page toolutil.GraphQLCursorPaginationInput) (StreamListOutput, error) {
			return StreamListInstance(ctx, c, StreamListInstanceInput{GraphQLCursorPaginationInput: page})
		},
		doCreate: func(ctx context.Context, c *gitlabclient.Client, f StreamCreateFields) (StreamCreateOutput, error) {
			return StreamCreateInstance(ctx, c, StreamCreateInstanceInput{StreamCreateFields: f})
		},
		doUpdate: func(ctx context.Context, c *gitlabclient.Client, f StreamUpdateFields) (StreamDestinationOutput, error) {
			return StreamUpdateInstance(ctx, c, StreamUpdateInstanceInput{StreamUpdateFields: f})
		},
		doDelete: StreamDeleteInstance,
	},
}

// gid is the global ID of the scope's destination n.
func (s streamScope) gid(n int) string { return fmt.Sprintf("gid://gitlab/%s/%d", s.gidType, n) }

// filterGID is the global ID of namespace filter 9 of the scope.
func (s streamScope) filterGID() string { return streamFilterGID(s.name) }

// node is a destination of the scope as GitLab answers it, with members added
// to it or written over it.
func (s streamScope) node(n int, members map[string]any) string {
	node := map[string]any{
		"id": s.gid(n), "name": "SIEM", "category": "http", "active": true,
		"config": map[string]any{
			"url":     streamTestURL,
			"headers": map[string]any{"Authorization": map[string]any{"value": streamTestHeader, "active": true}, "X-Off": map[string]any{"value": "", "active": false}},
		},
		"eventTypeFilters": []string{"user_created"},
		"namespaceFilters": []any{map[string]any{"id": s.filterGID(), "namespace": map[string]any{"id": "gid://gitlab/Group/4", "fullPath": "acme/app"}}},
	}
	if s.name == "group" {
		node["group"] = map[string]any{"id": "gid://gitlab/Group/3", "fullPath": "acme"}
	}
	maps.Copy(node, members)
	raw, err := json.Marshal(node)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// page wraps nodes in the answer of the scope's list.
func (s streamScope) page(nodes, endCursor string) string {
	connection := fmt.Sprintf(`{"nodes":[%s],"pageInfo":{"hasNextPage":%t,"hasPreviousPage":false,"endCursor":%q,"startCursor":""}}`, nodes, endCursor != "", endCursor)
	return s.connection(connection)
}

// streamNullNodes is a page GitLab answered with its list null.
const streamNullNodes = `{"nodes":null,"pageInfo":{"hasNextPage":false}}`

// connection wraps a connection, or null, in the answer of the scope's list.
func (s streamScope) connection(connection string) string {
	if s.name == "group" {
		return `{"group":{"externalAuditEventStreamingDestinations":` + connection + `}}`
	}
	return `{"auditEventsInstanceStreamingDestinations":` + connection + `}`
}

// streamFake is a GitLab that answers the scope's list and mutations and
// keeps what each was sent.
type streamFake struct {
	mu    sync.Mutex
	reads []map[string]any
	write []map[string]any
}

// client returns a client of the fake: list answers read n (from 0), and
// write answers a mutation, each with a whole body.
func (f *streamFake) client(t *testing.T, s streamScope, list func(n int) string, write string) *gitlabclient.Client {
	t.Helper()
	keep := func(w http.ResponseWriter, r *http.Request, into *[]map[string]any, body func(n int) string) {
		vars, err := testutil.ParseGraphQLVariables(r)
		if err != nil {
			t.Errorf("variables: %v", err)
		}
		f.mu.Lock()
		n := len(*into)
		*into = append(*into, vars)
		f.mu.Unlock()
		testutil.RespondJSON(w, http.StatusOK, body(n))
	}
	mutation := func(w http.ResponseWriter, r *http.Request) {
		keep(w, r, &f.write, func(int) string { return write })
	}
	return testutil.NewTestClient(t, testutil.GraphQLHandler(map[string]http.HandlerFunc{
		s.listRoot: func(w http.ResponseWriter, r *http.Request) { keep(w, r, &f.reads, list) },
		s.create:   mutation, s.update: mutation, s.remove: mutation,
	}))
}

// data is a body with an answer and no error.
func data(answer string) string { return `{"data":` + answer + `}` }

// refused is a body with a top-level error and no data.
func refused(message string) string {
	return fmt.Sprintf(`{"data":null,"errors":[{"message":%q}]}`, message)
}

// payload is a body of the mutation root with a destination, or null, and
// GitLab's reasons.
func payload(root, destination string, reasons ...string) string {
	return data(fmt.Sprintf(`{%q:{"errors":%s,"externalAuditEventDestination":%s}}`, root, asJSON(append([]string{}, reasons...)), destination))
}

// assertNoSecret fails when text holds a credential.
func assertNoSecret(t *testing.T, where, text string) {
	t.Helper()
	for _, secret := range streamSecrets {
		if strings.Contains(text, secret) {
			t.Errorf("%s shows %q:\n%s", where, secret, text)
		}
	}
}

// asJSON is v as JSON, of a type that always has one.
func asJSON(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// httpFields is a create of an http destination with everything it takes.
func httpFields() StreamCreateFields {
	return StreamCreateFields{
		Category: "http", Name: new("SIEM"), URL: new("https://new.example/hook"),
		Headers: []StreamHeaderInput{{Name: "Authorization", Value: new(streamTestNewHeader)}, {Name: "X-Off", Value: new(""), Active: new(false)}},
	}
}

// TestStreamList_PublishesTheSettingsAndNoCredential reads a page of two
// destinations, one of them null, and expects every setting, the header names
// without their values, the address without its credentials and the null one
// accounted for.
func TestStreamList_PublishesTheSettingsAndNoCredential(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			var fake streamFake
			client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, nil)+",null", "next")) }, "")
			out, err := s.list(t.Context(), client, toolutil.GraphQLCursorPaginationInput{First: new(2), After: "cur"})
			if err != nil {
				t.Fatalf("list error = %v", err)
			}
			want := StreamDestination{
				ID: 5, GID: s.gid(5), Name: "SIEM", Category: "http", Active: true, URL: streamTestShownURL,
				Headers:          []StreamHeader{{Name: "Authorization", Active: true, ValueSet: true}, {Name: "X-Off"}},
				EventTypeFilters: []string{"user_created"},
				NamespaceFilters: []StreamNamespaceFilter{{
					ID: 9, GID: s.filterGID(),
					Namespace: StreamNamespace{ID: 4, GID: "gid://gitlab/Group/4", FullPath: "acme/app"},
				}},
			}
			if s.name == "group" {
				want.Group = &StreamNamespace{ID: 3, GID: "gid://gitlab/Group/3", FullPath: "acme"}
			}
			if len(out.Destinations) != 1 || !reflect.DeepEqual(out.Destinations[0], want) {
				t.Errorf("destinations = %+v, want one of\n%+v", out.Destinations, want)
			}
			if !out.Pagination.HasNextPage || out.Pagination.EndCursor != "next" {
				t.Errorf("pagination = %+v, want the cursor GitLab answered", out.Pagination)
			}
			if !strings.Contains(out.partial, "answered 1 of the page's items null") {
				t.Errorf("partial = %q, want the null destination counted", out.partial)
			}
			wantVars := map[string]any{"first": float64(2), "after": "cur"}
			if s.name == "group" {
				wantVars["fullPath"] = "acme"
			}
			if !reflect.DeepEqual(fake.reads, []map[string]any{wantVars}) {
				t.Errorf("sent %v, want %v", fake.reads, wantVars)
			}
			assertNoSecret(t, "the structured answer", asJSON(out))
			assertNoSecret(t, "the card", FormatStreamListMarkdown(out))
		})
	}
}

// TestStreamList_UnansweredFilters_AreSaidToBeUnknown reads a destination
// whose namespace filters GitLab answered null, which is not having none.
func TestStreamList_UnansweredFilters_AreSaidToBeUnknown(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			var fake streamFake
			nodes := s.node(1, map[string]any{"namespaceFilters": nil}) + "," + s.node(2, map[string]any{"namespaceFilters": []any{}, "eventTypeFilters": []string{}})
			out, err := s.list(t.Context(), fake.client(t, s, func(int) string { return data(s.page(nodes, "")) }, ""), toolutil.GraphQLCursorPaginationInput{})
			if err != nil {
				t.Fatalf("list error = %v", err)
			}
			if first, second := out.Destinations[0], out.Destinations[1]; !first.NamespaceFiltersUnknown || first.NamespaceFilters == nil || second.NamespaceFiltersUnknown || second.EventTypeFilters == nil {
				t.Errorf("destinations = %+v, want the first alone with unknown filters and no nil list", out.Destinations)
			}
			if out.partial != "" {
				t.Errorf("partial = %q for a whole page", out.partial)
			}
		})
	}
}

// TestStreamList_NoDestination_SaysWhatItLeavesOpen reads an empty list, which
// is how GitLab answers a caller who may not see the instance's destinations,
// with no error. The card and the next steps of the structured answer have to
// say so, and to say of a subgroup that its top-level group may have some. An
// empty list of a top-level group is a group with none, since GitLab answers
// null to a caller who may not see one.
func TestStreamList_NoDestination_SaysWhatItLeavesOpen(t *testing.T) {
	group, instance := streamScopes[0], streamScopes[1]
	subgroup := group
	subgroup.list = func(ctx context.Context, c *gitlabclient.Client, page toolutil.GraphQLCursorPaginationInput) (StreamListOutput, error) {
		return StreamListGroup(ctx, c, StreamListGroupInput{GroupPath: "acme/app", GraphQLCursorPaginationInput: page})
	}
	for name, tt := range map[string]struct {
		scope streamScope
		want  string
	}{
		"group":    {scope: group},
		"subgroup": {scope: subgroup, want: streamSubgroupUnseen},
		"instance": {scope: instance, want: streamInstanceUnseen},
	} {
		t.Run(name, func(t *testing.T) {
			var fake streamFake
			out, err := tt.scope.list(t.Context(), fake.client(t, tt.scope, func(int) string { return data(tt.scope.page("", "")) }, ""), toolutil.GraphQLCursorPaginationInput{})
			if err != nil {
				t.Fatalf("list error = %v", err)
			}
			if out.Destinations == nil || len(out.Destinations) != 0 {
				t.Errorf("destinations = %#v, want an empty list", out.Destinations)
			}
			_, structured := toolutil.FinishToolResult(toolutil.MarkdownForResult(out), out, toolutil.ActionRoute{}, nil)
			card, answer := FormatStreamListMarkdown(out), asJSON(structured)
			if tt.want == "" {
				if card != toolutil.EmptyMessage("audit event streaming destinations") || strings.Contains(answer, "next_steps") {
					t.Errorf("card = %q and answer = %s, want nothing beside the empty list", card, answer)
				}
				return
			}
			if !strings.Contains(card, tt.want) {
				t.Errorf("the card lacks %q:\n%s", tt.want, card)
			}
			if !strings.Contains(answer, `"next_steps":[`+asJSON(tt.want)+`]`) {
				t.Errorf("the structured answer lacks %q:\n%s", tt.want, answer)
			}
		})
	}
}

// TestStreamUpdate_NoDestination_SaysWhatItLeavesOpen updates a destination
// of a list GitLab answers empty: a not found in each scope, which says of the
// instance that the caller may not be shown what is there.
func TestStreamUpdate_NoDestination_SaysWhatItLeavesOpen(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			var fake streamFake
			_, err := s.doUpdate(t.Context(), fake.client(t, s, func(int) string { return data(s.page("", "")) }, ""), StreamUpdateFields{DestinationID: "5", Active: new(true)})
			assertMentions(t, err, "no destination "+s.gid(5))
			if !errors.Is(err, gl.ErrNotFound) || len(fake.write) != 0 {
				t.Errorf("error = %v after %d writes, want a not found and none", err, len(fake.write))
			}
			if s.name == "instance" {
				assertMentions(t, err, streamInstanceUnseen)
			} else {
				assertMentions(t, err, "read its ID with the list of the same scope")
			}
		})
	}
}

// TestStreamList_WhatIsNotAPage_IsAnError answers the list with everything
// GitLab says instead of a page and expects an error that names the cause it
// gave, and the permission when it gave none.
func TestStreamList_WhatIsNotAPage_IsAnError(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			tests := []struct {
				name   string
				body   string
				want   string
				hinted bool
			}{
				{name: "a null connection", body: data(s.connection("null")), want: "answered the destinations as null", hinted: true},
				{name: "a page whose list is null", body: data(s.connection(streamNullNodes)), want: "answered the destinations as null", hinted: true},
				{name: "a page whose list is null, and why", body: withErrors(data(s.connection(streamNullNodes)), "timed out"), want: "timed out"},
				{name: "the refusal that names no cause", body: `{"data":` + s.connection("null") + `,"errors":[{"message":"` + toolutil.GraphQLResourceUnavailable + `"}]}`, want: toolutil.GraphQLResourceUnavailable, hinted: true},
				{name: "a refusal that names one", body: `{"data":` + s.connection("null") + `,"errors":[{"message":"insufficient scope"}]}`, want: "insufficient scope"},
				{name: "only null destinations", body: data(s.page("null", "")), want: "answered 1 of the page's items null"},
				{name: "settings it cannot read", body: data(s.page(s.node(5, map[string]any{"config": streamTestHeader}), "")), want: "destination " + s.gid(5) + ": GitLab answered its settings in a shape"},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var fake streamFake
					_, err := s.list(t.Context(), fake.client(t, s, func(int) string { return tt.body }, ""), toolutil.GraphQLCursorPaginationInput{})
					if err == nil || !strings.Contains(err.Error(), tt.want) {
						t.Fatalf("error = %v, want %q", err, tt.want)
					}
					if got := strings.Contains(err.Error(), s.hint); got != tt.hinted {
						t.Errorf("error %q carries the permission hint: %t, want %t", err, got, tt.hinted)
					}
					assertNoSecret(t, "the error", err.Error())
				})
			}
		})
	}
}

// TestStreamListGroup_NoGroup_IsNotFound tells a group GitLab does not answer
// from one with no destination.
func TestStreamListGroup_NoGroup_IsNotFound(t *testing.T) {
	s := streamScopes[0]
	var fake streamFake
	_, err := s.list(t.Context(), fake.client(t, s, func(int) string { return data(`{"group":null}`) }, ""), toolutil.GraphQLCursorPaginationInput{})
	if !errors.Is(err, gl.ErrNotFound) || !strings.Contains(err.Error(), "no group at group_path") {
		t.Errorf("error = %v, want a not found that names group_path", err)
	}
	_, err = s.list(t.Context(), fake.client(t, s, func(int) string { return refused(toolutil.GraphQLResourceUnavailable) }, ""), toolutil.GraphQLCursorPaginationInput{})
	if err == nil || !strings.Contains(err.Error(), streamGroupHint) {
		t.Errorf("error = %v, want the permission hint", err)
	}
	_, err = s.list(t.Context(), fake.client(t, s, func(int) string { return refused("insufficient scope") }, ""), toolutil.GraphQLCursorPaginationInput{})
	assertMentions(t, err, "insufficient scope")
	assertAlone(t, err, true)
}

// TestStreamCreate_SendsWhatWasGiven creates one destination of each category
// and holds the whole input that reached GitLab, what was left out included.
func TestStreamCreate_SendsWhatWasGiven(t *testing.T) {
	tests := []struct {
		name   string
		fields StreamCreateFields
		want   map[string]any
	}{
		{
			name: "http with headers and no token", fields: httpFields(),
			want: map[string]any{"category": "http", "name": "SIEM", "config": map[string]any{
				"url": "https://new.example/hook",
				"headers": map[string]any{
					"Authorization": map[string]any{"value": streamTestNewHeader, "active": true},
					"X-Off":         map[string]any{"value": "", "active": false},
				},
			}},
		},
		{
			name:   "http with a token and an empty name",
			fields: StreamCreateFields{Category: "http", Name: new(""), SecretToken: new(streamTestSent), StreamSettings: StreamSettings{URL: new("$SIEM")}},
			want:   map[string]any{"category": "http", "name": "", "secretToken": streamTestSent, "config": map[string]any{"url": "$SIEM"}},
		},
		{
			name: "aws, with spaces around the region",
			fields: StreamCreateFields{Category: "aws", SecretToken: new("k"), StreamSettings: StreamSettings{
				AccessKeyID: new("AKIA0123456789ABCDEF"), BucketName: new("audit.logs-1"), AWSRegion: new(" eu-west-1 "),
			}},
			want: map[string]any{"category": "aws", "secretToken": "k", "config": map[string]any{
				"accessKeyXid": "AKIA0123456789ABCDEF", "bucketName": "audit.logs-1", "awsRegion": "eu-west-1",
			}},
		},
		{
			name: "gcp",
			fields: StreamCreateFields{Category: "gcp", SecretToken: new("pem"), StreamSettings: StreamSettings{
				GoogleProjectID: new("audit-project"), ClientEmail: new("w@audit-project.iam.gserviceaccount.com"), LogID: new("gitlab/audit"),
			}},
			want: map[string]any{"category": "gcp", "secretToken": "pem", "config": map[string]any{
				"googleProjectIdName": "audit-project", "clientEmail": "w@audit-project.iam.gserviceaccount.com", "logIdName": "gitlab/audit",
			}},
		},
	}
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var fake streamFake
					client := fake.client(t, s, nil, payload(s.create, s.node(5, map[string]any{"secretToken": streamTestToken})))
					if _, err := s.doCreate(t.Context(), client, tt.fields); err != nil {
						t.Fatalf("create error = %v", err)
					}
					want := maps.Clone(tt.want)
					maps.Copy(want, s.createVars)
					if len(fake.write) != 1 || !reflect.DeepEqual(fake.write[0], want) {
						t.Errorf("sent %v\nwant %v", fake.write, want)
					}
				})
			}
		})
	}
}

// TestStreamCreate_AnswersTheTokenGitLabGeneratedOnce holds the token to the
// one answer that has a use for it: a call that sent its own is not told it
// back.
func TestStreamCreate_AnswersTheTokenGitLabGeneratedOnce(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for name, tt := range map[string]struct {
				sent *string
				want string
			}{
				"generated": {want: streamTestToken},
				"sent":      {sent: new(streamTestSent)},
			} {
				t.Run(name, func(t *testing.T) {
					var fake streamFake
					client := fake.client(t, s, nil, payload(s.create, s.node(5, map[string]any{"secretToken": streamTestToken})))
					fields := httpFields()
					fields.SecretToken = tt.sent
					out, err := s.doCreate(t.Context(), client, fields)
					if err != nil {
						t.Fatalf("create error = %v", err)
					}
					if out.SecretToken != tt.want {
						t.Errorf("secret_token = %q, want %q", out.SecretToken, tt.want)
					}
					if out.Destination.GID != s.gid(5) || (out.Destination.Group != nil) != (s.name == "group") {
						t.Errorf("destination = %+v, want the one GitLab answered", out.Destination)
					}
					out.SecretToken = ""
					assertNoSecret(t, "the rest of the answer", asJSON(out))
				})
			}
		})
	}
}

// TestStreamWrites_WhatGitLabRefuses_IsSaid answers a create and an update
// with everything GitLab says instead of the destination. A refusal that names
// its own cause is passed on with no suggestion after it.
func TestStreamWrites_WhatGitLabRefuses_IsSaid(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			writes := map[string]struct {
				root string
				run  func(*gitlabclient.Client) error
			}{
				"create": {root: s.create, run: func(c *gitlabclient.Client) error { _, err := s.doCreate(t.Context(), c, httpFields()); return err }},
				"update": {root: s.update, run: func(c *gitlabclient.Client) error {
					_, err := s.doUpdate(t.Context(), c, StreamUpdateFields{DestinationID: "5", Name: new("x")})
					return err
				}},
			}
			for name, write := range writes {
				tests := []struct {
					name  string
					body  string
					want  string
					alone bool
				}{
					{name: "a missing permission", body: refused(toolutil.GraphQLResourceUnavailable), want: s.hint},
					{name: "a named cause", body: refused("insufficient scope"), want: "insufficient scope", alone: true},
					{name: "no payload", body: data(`{"` + write.root + `":null}`), want: "neither the destination nor why"},
					{name: "the rate limit, with no destination", body: payload(write.root, "null", "This endpoint has been requested too many times. Try again later."), want: "requested too many times"},
					{name: "no destination and no reason", body: payload(write.root, "null"), want: "whether it was written is not known"},
					{name: "settings it cannot read", body: payload(write.root, s.node(5, map[string]any{"config": streamTestHeader, "secretToken": ""})), want: "the destination was " + name + "d: destination " + s.gid(5)},
				}
				for _, tt := range tests {
					t.Run(name+"/"+tt.name, func(t *testing.T) {
						var fake streamFake
						err := write.run(fake.client(t, s, func(int) string { return data(s.page(s.node(5, nil), "")) }, tt.body))
						if err == nil || !strings.Contains(err.Error(), tt.want) {
							t.Fatalf("error = %v, want %q", err, tt.want)
						}
						assertAlone(t, err, tt.alone)
						assertNoSecret(t, "the error", err.Error())
					})
				}
				t.Run(name+"/a fine-grained token that may not read it back", func(t *testing.T) {
					var fake streamFake
					client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, nil), "")) }, payload(write.root, "null"))
					client.SetAuthority(finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, ""))
					if err := write.run(client); !errors.Is(err, finegrained.ErrUnconfirmedWrite) {
						t.Errorf("error = %v, want an unconfirmed write", err)
					}
				})
			}
		})
	}
}

// TestStreamUpdate_TheReadBeforeItRefused_CarriesTheHintOfItsScope verifies
// that an update whose destination no page shows, beside a refusal that names
// no cause, ends with that refusal and the permission its scope takes, and
// writes nothing. Beside an error that names its cause it ends with that error
// alone.
func TestStreamUpdate_TheReadBeforeItRefused_CarriesTheHintOfItsScope(t *testing.T) {
	for _, s := range streamScopes {
		update := func(t *testing.T, said string) error {
			t.Helper()
			var fake streamFake
			page := func(int) string { return withErrors(data(s.page(s.node(6, nil), "")), said) }
			_, err := s.doUpdate(t.Context(), fake.client(t, s, page, ""), StreamUpdateFields{DestinationID: "5", Name: new("x")})
			if len(fake.write) != 0 {
				t.Errorf("GitLab was sent %d writes, want none", len(fake.write))
			}
			return err
		}
		t.Run(s.name, func(t *testing.T) {
			err := update(t, toolutil.GraphQLResourceUnavailable)
			if err == nil || !strings.Contains(err.Error(), toolutil.GraphQLResourceUnavailable) || !strings.Contains(err.Error(), s.hint) {
				t.Errorf("error = %v, want GitLab's refusal and the hint %q", err, s.hint)
			}
		})
		t.Run(s.name+"/a named cause", func(t *testing.T) {
			err := update(t, "timed out")
			assertMentions(t, err, "timed out")
			assertAlone(t, err, true)
		})
	}
}

// nullPropagated is what GitLab writes for a null that reached a position
// that cannot hold one, here the namespace of a filter the caller may not
// read. It writes it for a mutation it already ran.
const nullPropagated = "Cannot return null for non-nullable field NamespaceFilter.namespace"

// withErrors is body, an answer with no error, with top-level errors added.
func withErrors(body string, messages ...string) string {
	said := make([]map[string]string, 0, len(messages))
	for _, message := range messages {
		said = append(said, map[string]string{"message": message})
	}
	return strings.TrimSuffix(body, "}") + `,"errors":` + asJSON(said) + `}`
}

// streamWrite is a write that answers a destination: the root field of its
// mutation and the call.
type streamWrite struct {
	name string
	root string
	run  func(context.Context, *gitlabclient.Client) (StreamDestination, error)
}

// writes are the create and the update of the scope.
func (s streamScope) writes() []streamWrite {
	return []streamWrite{
		{name: s.name + "/create", root: s.create, run: func(ctx context.Context, c *gitlabclient.Client) (StreamDestination, error) {
			out, err := s.doCreate(ctx, c, httpFields())
			return out.Destination, err
		}},
		{name: s.name + "/update", root: s.update, run: func(ctx context.Context, c *gitlabclient.Client) (StreamDestination, error) {
			out, err := s.doUpdate(ctx, c, StreamUpdateFields{DestinationID: "5", Name: new("x")})
			return out.Destination, err
		}},
	}
}

// answered runs the write against a GitLab that answers it body, holds it to
// one write and returns what it answered.
func (w streamWrite) answered(t *testing.T, s streamScope, body string, authority *finegrained.Authority) (StreamDestination, error) {
	t.Helper()
	var fake streamFake
	client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, nil), "")) }, body)
	client.SetAuthority(authority)
	got, err := w.run(t.Context(), client)
	if len(fake.write) != 1 {
		t.Errorf("GitLab was sent %d writes, want one", len(fake.write))
	}
	return got, err
}

// TestStreamWrites_ANullOfTheFilters_IsASuccess answers a create and an
// update with the destination they left and the error GitLab writes about a
// filter it could not show, which is a success whose filters are unknown.
func TestStreamWrites_ANullOfTheFilters_IsASuccess(t *testing.T) {
	for _, s := range streamScopes {
		for _, write := range s.writes() {
			t.Run(write.name, func(t *testing.T) {
				body := withErrors(payload(write.root, s.node(5, map[string]any{"namespaceFilters": nil})), nullPropagated, nullPropagated)
				got, err := write.answered(t, s, body, nil)
				if err != nil || got.GID != s.gid(5) || !got.NamespaceFiltersUnknown {
					t.Errorf("answer = %+v, %v, want the destination with unknown filters", got, err)
				}
			})
		}
	}
}

// TestStreamWrites_ANullOfTheDestination_IsAnUnconfirmedWrite answers a
// create and an update GitLab ran with no destination and the error it writes
// about the null. It is a write to look for before sending it again, said in
// the words of the session, and beside any other error it is a refusal.
func TestStreamWrites_ANullOfTheDestination_IsAnUnconfirmedWrite(t *testing.T) {
	grained := finegrained.Unevaluated(&finegrained.Table{Version: "19.7.0-ee"}, finegrained.FallbackNone, "")
	const ran = "it was probably made: list the destinations before sending it again"
	for _, s := range streamScopes {
		for _, write := range s.writes() {
			nothing := data(`{"` + write.root + `":null}`)
			for _, tt := range []struct {
				name      string
				body      string
				authority *finegrained.Authority
				want      string
			}{
				{name: "with a payload", body: withErrors(payload(write.root, "null"), nullPropagated), want: ran},
				{name: "with no payload", body: withErrors(nothing, nullPropagated), want: ran},
				{name: "to a fine-grained token", body: withErrors(nothing, nullPropagated), authority: grained, want: "the write was probably committed"},
				{name: "beside a refusal", body: withErrors(payload(write.root, s.node(5, nil)), nullPropagated, "timed out"), want: nullPropagated + "; timed out"},
			} {
				t.Run(write.name+"/"+tt.name, func(t *testing.T) {
					_, err := write.answered(t, s, tt.body, tt.authority)
					assertMentions(t, err, tt.want)
					if errors.Is(err, finegrained.ErrUnconfirmedWrite) != (tt.authority != nil) {
						t.Errorf("error = %v, want an unconfirmed write for a fine-grained token alone", err)
					}
				})
			}
		}
	}
}

// streamUpdateSent is the update the fake was sent, less the ID, or nil.
func (f *streamFake) sent(t *testing.T, s streamScope) map[string]any {
	t.Helper()
	if len(f.write) != 1 {
		t.Fatalf("GitLab was sent %d writes, want one", len(f.write))
	}
	if f.write[0]["id"] != s.gid(5) {
		t.Errorf("id = %v, want %s", f.write[0]["id"], s.gid(5))
	}
	rest := maps.Clone(f.write[0])
	delete(rest, "id")
	return rest
}

// TestStreamUpdate_SendsOnlyWhatChanges updates a stored destination and
// holds what reached GitLab: nothing that was left out, and a config written
// whole, every header the call does not name with the value it has.
func TestStreamUpdate_SendsOnlyWhatChanges(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "true")
	kept := map[string]any{"value": streamTestHeader, "active": true}
	off := map[string]any{"value": "", "active": false}
	gcp := map[string]any{"category": "gcp", "config": map[string]any{"googleProjectIdName": "old-project", "clientEmail": "a@b", "logIdName": "own"}}
	tests := []struct {
		name   string
		stored map[string]any
		fields StreamUpdateFields
		want   map[string]any
	}{
		{
			name: "an empty log ID", stored: gcp, fields: StreamUpdateFields{StreamSettings: StreamSettings{LogID: new("")}},
			want: map[string]any{"config": map[string]any{"googleProjectIdName": "old-project", "clientEmail": "a@b", "logIdName": "audit-events"}},
		},
		{name: "turning it off", fields: StreamUpdateFields{Active: new(false)}, want: map[string]any{"active": false}},
		{name: "an empty name", fields: StreamUpdateFields{Name: new("")}, want: map[string]any{"name": ""}},
		{name: "a token", fields: StreamUpdateFields{SecretToken: new(streamTestSent)}, want: map[string]any{"secretToken": streamTestSent}},
		{name: "the category it has", fields: StreamUpdateFields{Category: new("http")}, want: map[string]any{"category": "http"}},
		{
			name: "an address", fields: StreamUpdateFields{StreamSettings: StreamSettings{URL: new("https://new.example")}},
			want: map[string]any{"config": map[string]any{"url": "https://new.example", "headers": map[string]any{"Authorization": kept, "X-Off": off}}},
		},
		{
			name: "a new header, and one renamed in case and turned off",
			fields: StreamUpdateFields{Headers: []StreamHeaderUpdateInput{
				{Name: "X-New", Value: new("v")}, {Name: "authorization", Active: new(false)},
			}},
			want: map[string]any{"config": map[string]any{"url": streamTestURL, "headers": map[string]any{
				"X-New": map[string]any{"value": "v", "active": true}, "authorization": map[string]any{"value": streamTestHeader, "active": false}, "X-Off": off,
			}}},
		},
		{
			name: "every header removed", fields: StreamUpdateFields{RemoveHeaders: []string{"AUTHORIZATION", "x-off"}},
			want: map[string]any{"config": map[string]any{"url": streamTestURL}},
		},
		{
			name: "another category",
			fields: StreamUpdateFields{Category: new("aws"), SecretToken: new("k"), StreamSettings: StreamSettings{
				AccessKeyID: new("AKIA0123456789ABCDEF"), BucketName: new("b"), AWSRegion: new("eu-west-1"),
			}},
			want: map[string]any{"category": "aws", "secretToken": "k", "config": map[string]any{
				"accessKeyXid": "AKIA0123456789ABCDEF", "bucketName": "b", "awsRegion": "eu-west-1",
			}},
		},
	}
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var fake streamFake
					client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, tt.stored), "")) }, payload(s.update, s.node(5, tt.stored)))
					fields := tt.fields
					fields.DestinationID = "5"
					out, err := s.doUpdate(t.Context(), client, fields)
					if err != nil {
						t.Fatalf("update error = %v", err)
					}
					if got := fake.sent(t, s); !reflect.DeepEqual(got, tt.want) {
						t.Errorf("sent %v\nwant %v", got, tt.want)
					}
					if out.Destination.GID != s.gid(5) {
						t.Errorf("destination = %+v, want the one GitLab answered", out.Destination)
					}
					assertNoSecret(t, "the answer", asJSON(out))
				})
			}
		})
	}
}

// streamLookup is a list an update looks for destination 5 in: what GitLab
// answers read n with, how many reads that takes, and how the update ends
// when it is not there.
type streamLookup struct {
	name     string
	page     func(n int) string
	reads    int
	want     string
	notFound bool
}

// streamLookups are the lists of a scope with the destination and without it.
func streamLookups(s streamScope) []streamLookup {
	always := func(body string) func(int) string { return func(int) string { return body } }
	other := func(cursor string) string { return data(s.page(s.node(1, nil), cursor)) }
	pages := []string{other("c1"), data(s.page("null,"+s.node(5, nil), ""))}
	noCursor := data(strings.Replace(s.page("", "x"), `"endCursor":"x"`, `"endCursor":""`, 1))
	failing := withErrors(other(""), "timed out")
	failed := []string{withErrors(other("c1"), "timed out"), withErrors(pages[1], "too slow")}
	unfound := []string{failed[0], withErrors(other(""), "too slow")}
	unreadable := data(s.page(s.node(5, map[string]any{"config": []any{}}), ""))
	missing := "no destination " + s.gid(5)
	return []streamLookup{
		{name: "on the second page", reads: 2, page: func(n int) string { return pages[n] }},
		{name: "on none", reads: 1, page: always(other("")), want: missing, notFound: true},
		{name: "on a cursor that repeats", reads: 2, page: always(other("c1")), want: missing, notFound: true},
		{name: "on a page that has a next one and no cursor", reads: 1, page: always(noCursor), want: missing, notFound: true},
		{name: "beside one GitLab hid", reads: 1, page: always(data(s.page("null", ""))), want: "answered 1 of them null, so nothing was changed"},
		{name: "beside an error", reads: 1, page: always(failing), want: "timed out"},
		{name: "after an error about another", reads: 2, page: func(n int) string { return failed[n] }},
		{name: "on none, after an error", reads: 2, page: func(n int) string { return unfound[n] }, want: "timed out"},
		{name: "on a list GitLab does not show", reads: 1, page: always(data(s.connection("null"))), want: s.hint},
		{name: "on a page whose list is null", reads: 1, page: always(data(s.connection(streamNullNodes))), want: "answered the destinations as null"},
		{name: "with settings it cannot read", reads: 1, page: always(unreadable), want: "so nothing was changed"},
		{name: "on a refused list", reads: 1, page: always(refused("insufficient scope")), want: "insufficient scope"},
	}
}

// TestStreamUpdate_LooksForTheDestinationInEveryPage walks the pages until
// the destination is there, and stops where GitLab stops or repeats itself.
func TestStreamUpdate_LooksForTheDestinationInEveryPage(t *testing.T) {
	for _, s := range streamScopes {
		for _, tt := range streamLookups(s) {
			t.Run(s.name+"/"+tt.name, func(t *testing.T) {
				var fake streamFake
				_, err := s.doUpdate(t.Context(), fake.client(t, s, tt.page, payload(s.update, s.node(5, nil))), StreamUpdateFields{DestinationID: "5", Active: new(true)})
				wantWrites := 1
				if tt.want != "" {
					wantWrites = 0
					assertMentions(t, err, tt.want)
				}
				if errors.Is(err, gl.ErrNotFound) != tt.notFound {
					t.Errorf("error = %v is not found: %t, want %t", err, !tt.notFound, tt.notFound)
				}
				if len(fake.reads) != tt.reads || len(fake.write) != wantWrites {
					t.Errorf("GitLab was sent %d reads and %d writes, want %d and %d (error %v)", len(fake.reads), len(fake.write), tt.reads, wantWrites, err)
				}
				if fake.reads[0]["first"] != float64(streamPageSize) || tt.reads == 2 && fake.reads[1]["after"] != "c1" {
					t.Errorf("reads = %v, want pages of %d that follow the cursor", fake.reads, streamPageSize)
				}
			})
		}
	}
}

// assertMentions fails unless err is an error that says want.
func assertMentions(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("error = %v, want %q", err, want)
	}
}

// assertAlone fails when alone is set, as it is for an error that names its own
// cause, and a suggestion of any kind follows err.
func assertAlone(t *testing.T, err error, alone bool) {
	t.Helper()
	if alone && err != nil && strings.Contains(err.Error(), "Suggestion:") {
		t.Errorf("error = %v, want no suggestion", err)
	}
}

// TestStreamDelete_SendsTheIDAndSaysWhatWent deletes one destination by its
// number and by its global ID, and passes on every refusal, one that names its
// cause with no suggestion after it.
func TestStreamDelete_SendsTheIDAndSaysWhatWent(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, id := range []string{"5", " 5 ", s.gid(5)} {
				t.Run(id, func(t *testing.T) {
					var fake streamFake
					out, err := s.doDelete(t.Context(), fake.client(t, s, nil, data(`{"`+s.remove+`":{"errors":[]}}`)), StreamDeleteInput{DestinationID: toolutil.StringOrInt(id)})
					if err != nil || out.Status != "success" || !strings.Contains(out.Message, "destination 5 of the "+s.name) {
						t.Errorf("delete = %+v, %v, want a success that names the destination", out, err)
					}
					if rest := fake.sent(t, s); len(rest) != 0 {
						t.Errorf("sent %v beside the ID", rest)
					}
				})
			}
			for name, tt := range map[string]struct {
				body, want string
				alone      bool
			}{
				"a missing permission": {body: refused(toolutil.GraphQLResourceUnavailable), want: s.hint},
				"a named cause":        {body: refused("insufficient scope"), want: "insufficient scope", alone: true},
				"no payload":           {body: data(`{"` + s.remove + `":null}`), want: "neither a result nor an error"},
				"a reason":             {body: data(`{"` + s.remove + `":{"errors":["it is locked"]}}`), want: "it is locked", alone: true},
			} {
				t.Run(name, func(t *testing.T) {
					var fake streamFake
					_, err := s.doDelete(t.Context(), fake.client(t, s, nil, tt.body), StreamDeleteInput{DestinationID: "5"})
					assertMentions(t, err, tt.want)
					assertAlone(t, err, tt.alone)
				})
			}
		})
	}
}

// TestStreamActions_WhatGitLabWouldRefuse_SendNothing refuses every input the
// handlers can judge before a request, by the name of the parameter and
// without its value.
func TestStreamActions_WhatGitLabWouldRefuse_SendNothing(t *testing.T) {
	create := func(change func(*StreamCreateFields)) func(streamScope, *gitlabclient.Client) error {
		return func(s streamScope, c *gitlabclient.Client) error {
			fields := httpFields()
			change(&fields)
			_, err := s.doCreate(context.Background(), c, fields)
			return err
		}
	}
	update := func(fields StreamUpdateFields) func(streamScope, *gitlabclient.Client) error {
		return func(s streamScope, c *gitlabclient.Client) error {
			if fields.DestinationID == "" {
				fields.DestinationID = "5"
			}
			_, err := s.doUpdate(context.Background(), c, fields)
			return err
		}
	}
	remove := func(id func(streamScope) string) func(streamScope, *gitlabclient.Client) error {
		return func(s streamScope, c *gitlabclient.Client) error {
			_, err := s.doDelete(context.Background(), c, StreamDeleteInput{DestinationID: toolutil.StringOrInt(id(s))})
			return err
		}
	}
	bad := toolutil.GraphQLCursorPaginationInput{First: new(1), Last: new(1)}
	tests := []struct {
		name string
		run  func(streamScope, *gitlabclient.Client) error
		want string
	}{
		{name: "list, both ends of the page", want: "last", run: func(s streamScope, c *gitlabclient.Client) error {
			_, err := s.list(context.Background(), c, bad)
			return err
		}},
		{name: "create, no category", run: create(func(f *StreamCreateFields) { f.Category = "" }), want: "category"},
		{name: "create, a category GitLab lacks", run: create(func(f *StreamCreateFields) { f.Category = "amazonS3" }), want: "category"},
		{name: "create, a long name", run: create(func(f *StreamCreateFields) { f.Name = new(strings.Repeat("n", 73)) }), want: "name is longer than the 72"},
		{name: "create, no address", run: create(func(f *StreamCreateFields) { f.URL = nil }), want: "needs url"},
		{name: "create, a bad address", run: create(func(f *StreamCreateFields) { f.URL = new("ftp://sent-token") }), want: "url must be"},
		{name: "create, a setting of another category", run: create(func(f *StreamCreateFields) { f.BucketName = new("b") }), want: "bucket_name is a setting of the aws category"},
		{name: "create, a short token", run: create(func(f *StreamCreateFields) { f.SecretToken = new("sent-token") }), want: "must have 16 to 24 characters, and this one has 10"},
		{name: "create, an empty header list", run: create(func(f *StreamCreateFields) { f.Headers = []StreamHeaderInput{} }), want: "headers is an empty list"},
		{name: "create, a header with no value", run: create(func(f *StreamCreateFields) { f.Headers[0].Value = nil }), want: "no header Authorization"},
		{name: "create, the verification header", run: create(func(f *StreamCreateFields) { f.Headers[0].Name = "x-gitlab-event-streaming-token" }), want: "headers cannot add " + streamTokenHeader},
		{name: "create, no key", want: "needs secret_token", run: create(func(f *StreamCreateFields) {
			*f = StreamCreateFields{Category: "aws", AccessKeyID: new("AKIA0123456789ABCDEF"), BucketName: new("b"), AWSRegion: new("eu-west-1")}
		})},
		{name: "create, headers on aws", want: "headers is a setting of the http category", run: create(func(f *StreamCreateFields) {
			*f = StreamCreateFields{Category: "aws", SecretToken: new("k"), Headers: f.Headers, AccessKeyID: new("AKIA0123456789ABCDEF"), BucketName: new("b"), AWSRegion: new("eu-west-1")}
		})},
		{name: "update, no ID", run: update(StreamUpdateFields{DestinationID: " ", Active: new(true)}), want: "destination_id"},
		{name: "update, nothing to change", run: update(StreamUpdateFields{}), want: "nothing to change"},
		{name: "update, a category GitLab lacks", run: update(StreamUpdateFields{Category: new("")}), want: "category"},
		{name: "update, a long name", run: update(StreamUpdateFields{Name: new(strings.Repeat("n", 73))}), want: "name is longer"},
		{name: "update, an empty address", run: update(StreamUpdateFields{URL: new("")}), want: "url must be"},
		{name: "update, an empty header list", run: update(StreamUpdateFields{Headers: []StreamHeaderUpdateInput{}}), want: "headers is an empty list"},
		{name: "update, an empty removal list", run: update(StreamUpdateFields{RemoveHeaders: []string{}}), want: "remove_headers is an empty list"},
		{name: "delete, a word", run: remove(func(streamScope) string { return "siem" }), want: `destination_id "siem" is not a positive number`},
		{name: "delete, zero", run: remove(func(streamScope) string { return "0" }), want: "not a positive number"},
		{name: "delete, a global ID of zero", run: remove(func(s streamScope) string { return s.gid(0) }), want: "not a global ID of this scope"},
		{name: "delete, a global ID with no number", run: remove(func(s streamScope) string { return "gid://gitlab/" + s.gidType }), want: "not a global ID of this scope"},
		{name: "delete, a destination of the other scope", want: "not a global ID of this scope", run: remove(func(s streamScope) string {
			i := slices.IndexFunc(streamScopes, func(o streamScope) bool { return o.name != s.name })
			return streamScopes[i].gid(5)
		})},
	}
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					err := tt.run(s, testutil.NewTestClient(t, testutil.ForbiddenHandler(t)))
					if err == nil || !strings.Contains(err.Error(), tt.want) {
						t.Fatalf("error = %v, want %q", err, tt.want)
					}
					assertNoSecret(t, "the error", err.Error())
				})
			}
		})
	}
}

// TestStreamGroupActions_BlankGroup_SendNothing refuses a group_path of
// blanks in each action that takes one.
func TestStreamGroupActions_BlankGroup_SendNothing(t *testing.T) {
	calls := map[string]func(*gitlabclient.Client) error{
		"list": func(c *gitlabclient.Client) error {
			_, err := StreamListGroup(t.Context(), c, StreamListGroupInput{GroupPath: " "})
			return err
		},
		"create": func(c *gitlabclient.Client) error {
			_, err := StreamCreateGroup(t.Context(), c, StreamCreateGroupInput{GroupPath: " ", StreamCreateFields: httpFields()})
			return err
		},
		"update": func(c *gitlabclient.Client) error {
			_, err := StreamUpdateGroup(t.Context(), c, StreamUpdateGroupInput{GroupPath: " ", DestinationID: "5", Active: new(true)})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(testutil.NewTestClient(t, testutil.ForbiddenHandler(t))); err == nil || !strings.Contains(err.Error(), "group_path") {
				t.Errorf("error = %v, want it to name group_path", err)
			}
		})
	}
}

// TestStreamUpdate_WhatTheDestinationDoesNotTake_IsRefused refuses, after the
// read and before any write, what only the stored destination can refuse.
func TestStreamUpdate_WhatTheDestinationDoesNotTake_IsRefused(t *testing.T) {
	aws := map[string]any{"category": "aws", "config": map[string]any{"accessKeyXid": "AKIA0123456789ABCDEF", "bucketName": "b", "awsRegion": "eu-west-1"}}
	many := make([]StreamHeaderUpdateInput, 0, streamMaxHeaders-1)
	for i := range streamMaxHeaders - 1 {
		many = append(many, StreamHeaderUpdateInput{Name: fmt.Sprintf("X-%d", i), Value: new("v")})
	}
	tests := []struct {
		name   string
		stored map[string]any
		fields StreamUpdateFields
		want   string
	}{
		{name: "a setting of another category", stored: aws, fields: StreamUpdateFields{StreamSettings: StreamSettings{URL: new("https://new.example")}}, want: "url is a setting of the http category, and this destination's is aws"},
		{name: "headers on aws", stored: aws, fields: StreamUpdateFields{Headers: []StreamHeaderUpdateInput{{Name: "X", Value: new("v")}}}, want: "headers and remove_headers are settings of the http category"},
		{name: "removing headers on aws", stored: aws, fields: StreamUpdateFields{RemoveHeaders: []string{"X"}}, want: "headers and remove_headers are settings of the http category"},
		{name: "an empty key", stored: aws, fields: StreamUpdateFields{SecretToken: new(" ")}, want: "secret_token cannot be empty"},
		{name: "a short token", fields: StreamUpdateFields{SecretToken: new("sent-token")}, want: "16 to 24 characters"},
		{name: "another category with no secret", fields: StreamUpdateFields{Category: new("aws")}, want: "from http to aws needs secret_token"},
		{name: "another category with no settings", fields: StreamUpdateFields{Category: new("aws"), SecretToken: new("k")}, want: "needs access_key_id"},
		{name: "a header it lacks with no value", fields: StreamUpdateFields{Headers: []StreamHeaderUpdateInput{{Name: "X-New"}}}, want: "no header X-New"},
		{name: "removing a header it lacks", fields: StreamUpdateFields{RemoveHeaders: []string{"X-New"}}, want: "does not have, or names it twice: X-New"},
		{name: "removing one twice", fields: StreamUpdateFields{RemoveHeaders: []string{"X-Off", "x-off"}}, want: "names it twice: x-off"},
		{name: "one header too many", fields: StreamUpdateFields{Headers: many}, want: "would have 21 custom headers, and GitLab accepts 20"},
	}
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					var fake streamFake
					fields := tt.fields
					fields.DestinationID = "5"
					_, err := s.doUpdate(t.Context(), fake.client(t, s, func(int) string { return data(s.page(s.node(5, tt.stored), "")) }, ""), fields)
					if err == nil || !strings.Contains(err.Error(), tt.want) {
						t.Fatalf("error = %v, want %q", err, tt.want)
					}
					if len(fake.write) != 0 {
						t.Errorf("GitLab was sent %v", fake.write)
					}
					assertNoSecret(t, "the error", err.Error())
				})
			}
		})
	}
}

// TestStreamActions_CarryTheCallersContext ends the context when the first
// request arrives and expects every action to end with it.
func TestStreamActions_CarryTheCallersContext(t *testing.T) {
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for name, run := range map[string]func(context.Context, *gitlabclient.Client) error{
				"list": func(ctx context.Context, c *gitlabclient.Client) error {
					_, err := s.list(ctx, c, toolutil.GraphQLCursorPaginationInput{})
					return err
				},
				"create": func(ctx context.Context, c *gitlabclient.Client) error {
					_, err := s.doCreate(ctx, c, httpFields())
					return err
				},
				"update": func(ctx context.Context, c *gitlabclient.Client) error {
					_, err := s.doUpdate(ctx, c, StreamUpdateFields{DestinationID: "5", Active: new(false)})
					return err
				},
				"delete": func(ctx context.Context, c *gitlabclient.Client) error {
					_, err := s.doDelete(ctx, c, StreamDeleteInput{DestinationID: "5"})
					return err
				},
			} {
				t.Run(name, func(t *testing.T) {
					ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
						testutil.RespondJSON(w, http.StatusOK, `{"data":{}}`)
					})
					if err := run(ctx, client); !errors.Is(err, context.Canceled) {
						t.Errorf("error = %v, want the cancellation", err)
					}
				})
			}
		})
	}
}

// streamListComplexity is what each list costs at the largest page GitLab
// serves, by GitLab's own estimate.
var streamListComplexity = map[string]int{"group": 22, "instance": 18}

// TestStreamListDocuments_Complexity_AreUnderGitLabsLimit holds each list to
// the figure recorded above and to the limit GitLab refuses a query over.
func TestStreamListDocuments_Complexity_AreUnderGitLabsLimit(t *testing.T) {
	for name, document := range map[string]string{"group": queryStreamListGroup, "instance": queryStreamListInstance} {
		t.Run(name, func(t *testing.T) {
			got, err := testutil.GitLabQueryComplexity(document, map[string]any{"fullPath": "acme", "first": 100})
			if err != nil {
				t.Fatalf("GitLabQueryComplexity() error = %v", err)
			}
			if got != streamListComplexity[name] || got > testutil.GitLabAuthenticatedMaxComplexity {
				t.Errorf("costs %d, want the recorded %d, under GitLab's %d", got, streamListComplexity[name], testutil.GitLabAuthenticatedMaxComplexity)
			}
		})
	}
}
