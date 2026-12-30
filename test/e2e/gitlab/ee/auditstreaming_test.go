// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// auditstreaming_test.go covers the audit event streaming destinations of a
// top-level group and of the instance: what each write leaves is proved by
// the list of its scope, the updates that send the audit trail elsewhere or
// replace a secret are refused until they are confirmed, and no answer holds
// a header value or a token but the one GitLab generates for a new
// destination. The receivers are on a reserved domain that never resolves, so
// nothing a destination is sent leaves the instance.

package ee

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/auditevents"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The credentials the scenarios send, none of them real and none of them
// allowed in an answer.
const (
	streamHeaderValue = "Bearer e2e-header-value"
	streamSentToken   = "e2e-sent-token-01234"
	streamAWSSecret   = "e2e-secret-access-key"
)

// streamReceiver is an address of the given host on the reserved domain.
func streamReceiver(e *harness.Env, host string) string {
	return "https://" + host + ".invalid/" + e.Name("audit")
}

// streamName names a surface's destination, or its bucket, within the 63
// characters a bucket takes, which a name made of the test's own would not
// keep to. Only a run identifier an operator chose can be long enough to be
// cut.
func streamName(e *harness.Env, surface harness.Surface) string {
	name := "e2e-" + string(surface) + "-" + e.RunID()
	return name[:min(len(name), 63)]
}

// listedStream lists a scope's destinations and returns the one with the ID
// given, or nil. It holds the whole answer to showing none of the secrets.
func listedStream(e *harness.Env, s *harness.Session, list harness.ActionID, params map[string]any, id int64, secrets ...string) *auditevents.StreamDestination {
	e.T.Helper()
	raw := harness.Do[json.RawMessage](s, list, withParams(params, map[string]any{"first": 100}))
	for _, secret := range secrets {
		if strings.Contains(string(raw), secret) {
			e.T.Errorf("%s shows a secret of a destination", list)
		}
	}
	var listed auditevents.StreamListOutput
	if err := json.Unmarshal(raw, &listed); err != nil {
		e.T.Fatalf("%s answered what does not decode as its output: %v", list, err)
	}
	at := slices.IndexFunc(listed.Destinations, func(d auditevents.StreamDestination) bool { return d.ID == id })
	if at < 0 {
		return nil
	}
	return &listed.Destinations[at]
}

// streamFilterActions are the filter actions of one scope.
type streamFilterActions struct {
	list, allowAdd, allowRemove, denyAdd, denyRemove, namespaceAdd, namespaceRemove harness.ActionID
}

// The filter actions of each scope.
var (
	groupStreamFilters = streamFilterActions{
		list: actionAuditStreamListGroup, allowAdd: actionAuditStreamAllowAddGroup, allowRemove: actionAuditStreamAllowRemoveGroup,
		denyAdd: actionAuditStreamDenyAddGroup, denyRemove: actionAuditStreamDenyRemoveGroup,
		namespaceAdd: actionAuditStreamNamespaceAddGroup, namespaceRemove: actionAuditStreamNamespaceRemoveGroup,
	}
	instanceStreamFilters = streamFilterActions{
		list: actionAuditStreamListInstance, allowAdd: actionAuditStreamAllowAddInstance, allowRemove: actionAuditStreamAllowRemoveInstance,
		denyAdd: actionAuditStreamDenyAddInstance, denyRemove: actionAuditStreamDenyRemoveInstance,
		namespaceAdd: actionAuditStreamNamespaceAddInstance, namespaceRemove: actionAuditStreamNamespaceRemoveInstance,
	}
)

// changeEventFilters puts types on both lists of a destination and takes them
// off again. The list of the scope proves the allowlist. GitLab publishes no
// read of the denylist, so the answer of a second add, which is the whole
// list, proves the first one, and a type that can be allowed once it is off
// the denylist proves the removal, since GitLab refuses one on either list.
func changeEventFilters(e *harness.Env, s *harness.Session, actions streamFilterActions, scope map[string]any, id int64) {
	e.T.Helper()
	call := func(types ...string) map[string]any {
		return map[string]any{"destination_id": id, "event_type_filters": types}
	}
	assertTypes := func(what string, got []string, want ...string) {
		e.T.Helper()
		slices.Sort(got)
		if !slices.Equal(got, want) {
			e.T.Errorf("%s is %v, want %v", what, got, want)
		}
	}
	allowed := func() []string {
		e.T.Helper()
		listed := listedStream(e, s, actions.list, scope, id)
		if listed == nil {
			e.T.Fatalf("%s no longer has destination %d", actions.list, id)
		}
		return listed.EventTypeFilters
	}

	added := harness.Do[auditevents.StreamEventFiltersOutput](s, actions.allowAdd, call("group_created", "project_created"))
	assertTypes("the allowlist the add answers", added.EventTypeFilters, "group_created", "project_created")
	assertTypes("the allowlist after the add", allowed(), "group_created", "project_created")

	harness.DoVoid(s, actions.denyAdd, call("member_created"))
	denied := harness.Do[auditevents.StreamEventFiltersOutput](s, actions.denyAdd, call("project_archived"))
	assertTypes("the denylist the second add answers", denied.EventTypeFilters, "member_created", "project_archived")
	assertTypes("the allowlist after the denylist changed", allowed(), "group_created", "project_created")

	harness.DoVoid(s, actions.denyRemove, call("member_created", "project_archived"))
	harness.DoVoid(s, actions.allowAdd, call("member_created", "project_archived"))
	harness.DoVoid(s, actions.allowRemove, call("group_created", "member_created", "project_archived"))
	assertTypes("the allowlist after the removal", allowed(), "project_created")
	harness.DoVoid(s, actions.allowRemove, call("project_created"))
	assertTypes("the allowlist after the last removal", allowed())
}

// changeNamespaceFilter limits a destination to one namespace and lifts the
// limit, each proved by the list of the scope.
func changeNamespaceFilter(e *harness.Env, s *harness.Session, actions streamFilterActions, scope map[string]any, id int64, path string) {
	e.T.Helper()
	filters := func() []auditevents.StreamNamespaceFilter {
		e.T.Helper()
		listed := listedStream(e, s, actions.list, scope, id)
		if listed == nil {
			e.T.Fatalf("%s no longer has destination %d", actions.list, id)
		}
		return listed.NamespaceFilters
	}
	created := harness.Do[auditevents.StreamNamespaceFilterOutput](s, actions.namespaceAdd, map[string]any{"destination_id": id, "namespace_path": path})
	if got := filters(); len(got) != 1 || got[0].ID == 0 || got[0].ID != created.Filter.ID || got[0].Namespace.FullPath != path {
		e.T.Errorf("the namespace filters are %+v, want the new one, %d, on %s", got, created.Filter.ID, path)
	}
	harness.DoVoid(s, actions.namespaceRemove, map[string]any{"namespace_filter_id": created.Filter.ID})
	if got := filters(); len(got) != 0 {
		e.T.Errorf("the namespace filters after the delete are %+v, want none", got)
	}
}

// TestAuditEventDefinitions_List_NamesTheTypesTheFiltersTake pages through
// the event types the instance defines, and expects the ones the filters are
// given above among them.
func TestAuditEventDefinitions_List_NamesTheTypesTheFiltersTake(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		wanted := map[string]bool{"group_created": true, "project_created": true, "member_created": true, "project_archived": true}
		params := map[string]any{"first": 100}
		// sequential: each page is asked for with the cursor of the one before.
		for range 50 {
			page := harness.Do[auditevents.DefinitionListOutput](s, actionAuditDefinitionList, params)
			for _, definition := range page.Definitions {
				if definition.Name == "" || definition.Description == "" || definition.FeatureCategory == "" {
					e.T.Errorf("%s answered a type with no name, description or category: %+v", actionAuditDefinitionList, definition)
				}
				delete(wanted, definition.Name)
			}
			if !page.Pagination.HasNextPage {
				break
			}
			params["after"] = page.Pagination.EndCursor
		}
		if len(wanted) != 0 {
			e.T.Errorf("%s lacks the types %v", actionAuditDefinitionList, wanted)
		}
	})
}

// TestAuditStreaming_GroupDestination_CreateUpdateDelete walks one HTTP
// destination per surface through its life in a shared top-level group:
// created without a token, which GitLab generates and only the create
// answers, pointed at another address once that is confirmed, with the header
// the update does not name still there, and deleted.
//
// GitLab takes 10 creates and updates of a group's destinations a minute from
// one user, so each surface makes three. A group's destination has a denylist
// from GitLab 19.1 on.
func TestAuditStreaming_GroupDestination_CreateUpdateDelete(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate), harness.GitLabAtLeast(19, 1)))

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Group {
		return fixture.NewGroup(e, fixture.WithGroupNamePrefix("audit-stream"))
	}, func(e *harness.Env, surface harness.Surface, group fixture.Group) {
		s := e.On(surface)
		scope := map[string]any{"group_path": group.Path}
		name, first, second := streamName(e, surface), streamReceiver(e, "siem"), streamReceiver(e, "other-siem")

		created := harness.Do[auditevents.StreamCreateOutput](s, actionAuditStreamCreateGroup, withParams(scope, map[string]any{
			"category": "http", "name": name, "url": first,
			"headers": []any{map[string]any{"name": "Authorization", "value": streamHeaderValue}},
		}))
		id, token := created.Destination.ID, created.SecretToken
		if id == 0 || token == "" || created.Destination.URL != first || !created.Destination.Active || created.Destination.Group == nil {
			e.T.Fatalf("%s answered destination %+v and a token: %t, want an active one of the group on %s with a generated token", actionAuditStreamCreateGroup, created.Destination, token != "", first)
		}
		named := map[string]any{"destination_id": id}
		target := withParams(scope, named)

		got := listedStream(e, s, actionAuditStreamListGroup, scope, id, streamHeaderValue, token)
		if got == nil || got.Name != name || got.Category != "http" || got.URL != first {
			e.T.Fatalf("%s answered %+v for the new destination, want %s on %s", actionAuditStreamListGroup, got, name, first)
		}
		if want := (auditevents.StreamHeader{Name: "Authorization", Active: true, ValueSet: true}); len(got.Headers) != 1 || got.Headers[0] != want {
			e.T.Errorf("%s answered headers %+v, want %+v", actionAuditStreamListGroup, got.Headers, want)
		}
		changeEventFilters(e, s, groupStreamFilters, scope, id)
		changeNamespaceFilter(e, s, groupStreamFilters, scope, id, fixture.NewSubgroup(e, group).Path)

		redirect := withParams(target, map[string]any{"url": second})
		unconfirmed := harness.ExpectToolError(s, actionAuditStreamUpdateGroup, redirect, "confirm=true")
		// The question breaks the scheme of the addresses it quotes, so that no
		// client turns one into a link.
		assertMentions(e, "the unconfirmed move of the group's destination", unconfirmed, "https[:]//other-siem.invalid", "instead of")
		if kept := listedStream(e, s, actionAuditStreamListGroup, scope, id); kept == nil || kept.URL != first {
			e.T.Errorf("after the unconfirmed update the destination is %+v, want it still on %s", kept, first)
		}
		harness.DoVoid(s, actionAuditStreamUpdateGroup, withParams(redirect, map[string]any{"confirm": true}))
		// Turning it off asks nothing, and the settings it does not name stay.
		harness.DoVoid(s, actionAuditStreamUpdateGroup, withParams(target, map[string]any{"active": false}))
		moved := listedStream(e, s, actionAuditStreamListGroup, scope, id, streamHeaderValue, token)
		if moved == nil || moved.URL != second || moved.Active || len(moved.Headers) != 1 || !moved.Headers[0].ValueSet {
			e.T.Errorf("after both updates the destination is %+v, want it off, on %s and with its header", moved, second)
		}

		harness.DoVoid(s, actionAuditStreamDeleteGroup, named)
		if after := listedStream(e, s, actionAuditStreamListGroup, scope, id); after != nil {
			e.T.Errorf("after the delete the group still has destination %d: %+v", id, after)
		}
	})
}

// TestAuditStreaming_InstanceDestination_CreateUpdateDelete walks one
// destination per surface through its life on the instance: created on HTTP
// with a token of the caller's, which the create does not repeat, renamed and
// given a header with nothing asked, moved to an S3 bucket once that is
// confirmed, and deleted. The instance's has a denylist from GitLab 19.6 on.
func TestAuditStreaming_InstanceDestination_CreateUpdateDelete(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate), harness.NeedAdmin, harness.GitLabAtLeast(19, 6)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		renamed, url := streamName(e, surface), streamReceiver(e, "instance-siem")

		created := harness.Do[auditevents.StreamCreateOutput](s, actionAuditStreamCreateInstance, map[string]any{
			"category": "http", "url": url, "secret_token": streamSentToken,
		})
		id := created.Destination.ID
		if id == 0 || created.SecretToken != "" || created.Destination.Name == "" || created.Destination.Group != nil {
			e.T.Fatalf("%s answered %+v and a token: %t, want a destination GitLab named, of no group, and no token", actionAuditStreamCreateInstance, created.Destination, created.SecretToken != "")
		}
		target := map[string]any{"destination_id": id}
		deleted := false
		e.Defer("instance audit event destination deleted", func(ctx context.Context) error {
			if deleted {
				return nil
			}
			_, err := harness.Undo[any](ctx, s, actionAuditStreamDeleteInstance, target)
			return err
		})

		harness.DoVoid(s, actionAuditStreamUpdateInstance, withParams(target, map[string]any{
			"name": renamed, "headers": []any{map[string]any{"name": "X-E2E", "value": streamHeaderValue}},
		}))
		got := listedStream(e, s, actionAuditStreamListInstance, nil, id, streamHeaderValue, streamSentToken)
		if got == nil || got.Name != renamed || got.URL != url || len(got.Headers) != 1 || got.Headers[0].Name != "X-E2E" {
			e.T.Fatalf("%s answered %+v, want %s on %s with the header X-E2E", actionAuditStreamListInstance, got, renamed, url)
		}
		changeEventFilters(e, s, instanceStreamFilters, nil, id)
		changeNamespaceFilter(e, s, instanceStreamFilters, nil, id, fixture.NewProject(e).Path)

		// The region is one no AWS address resolves for.
		bucket := strings.ReplaceAll(strings.ToLower(streamName(e, surface)), "_", "-")
		toS3 := withParams(target, map[string]any{
			"category": "aws", "access_key_id": "E2ENOTAREALKEYID", "bucket_name": bucket, "aws_region": "e2e-none-1", "secret_token": streamAWSSecret,
		})
		unconfirmed := harness.ExpectToolError(s, actionAuditStreamUpdateInstance, toS3, "confirm=true")
		assertMentions(e, "the unconfirmed change of the instance's destination", unconfirmed, "category", "bucket_name", "secret")
		if strings.Contains(unconfirmed, streamAWSSecret) {
			e.T.Errorf("the refusal shows the secret the call sent")
		}
		harness.DoVoid(s, actionAuditStreamUpdateInstance, withParams(toS3, map[string]any{"confirm": true, "active": false}))
		moved := listedStream(e, s, actionAuditStreamListInstance, nil, id, streamAWSSecret, streamHeaderValue)
		if moved == nil || moved.Category != "aws" || moved.BucketName != bucket || moved.URL != "" || len(moved.Headers) != 0 || moved.Active {
			e.T.Errorf("after the change the destination is %+v, want an S3 one on %s that is off", moved, bucket)
		}

		harness.DoVoid(s, actionAuditStreamDeleteInstance, target)
		deleted = true
		if after := listedStream(e, s, actionAuditStreamListInstance, nil, id); after != nil {
			e.T.Errorf("after the delete the instance still has destination %d: %+v", id, after)
		}
	})
}
