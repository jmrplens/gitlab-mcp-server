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

// TestAuditStreaming_GroupDestination_CreateUpdateDelete walks one HTTP
// destination per surface through its life in a shared top-level group:
// created without a token, which GitLab generates and only the create
// answers, pointed at another address once that is confirmed, with the header
// the update does not name still there, and deleted.
//
// GitLab takes 10 creates and updates of a group's destinations a minute from
// one user, so each surface makes three.
func TestAuditStreaming_GroupDestination_CreateUpdateDelete(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate)))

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

		redirect := withParams(target, map[string]any{"url": second})
		unconfirmed := harness.ExpectToolError(s, actionAuditStreamUpdateGroup, redirect, "confirm=true")
		assertMentions(e, "the unconfirmed move of the group's destination", unconfirmed, "https://other-siem.invalid", "instead of")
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
// confirmed, and deleted.
func TestAuditStreaming_InstanceDestination_CreateUpdateDelete(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate), harness.NeedAdmin))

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
