// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// streaming_guard_test.go holds the update of a destination to the
// confirmation it owes: none for a call that neither sends the audit trail
// elsewhere nor loses a secret, and one, before anything is written, for a
// call that does.

package auditevents

import (
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// streamGuardCase is one update of a stored destination with the changes the
// question names, or none when the call goes out unasked.
type streamGuardCase struct {
	name   string
	stored map[string]any
	fields StreamUpdateFields
	want   string
}

// streamGuardCases are the updates the guard is walked through.
func streamGuardCases() []streamGuardCase {
	aws := map[string]any{"category": "aws", "config": map[string]any{"accessKeyXid": "AKIA0123456789ABCDEF", "bucketName": "old", "awsRegion": "eu-west-1"}}
	gcp := map[string]any{"category": "gcp", "config": map[string]any{"googleProjectIdName": "old-project", "clientEmail": "a@b"}}
	return []streamGuardCase{
		{name: "a name and active", fields: StreamUpdateFields{Name: new("x"), Active: new(false)}},
		{name: "the category it has", fields: StreamUpdateFields{Category: new("http")}},
		{name: "the address it has", fields: StreamUpdateFields{StreamSettings: StreamSettings{URL: new(streamTestURL)}}},
		{name: "a new header", fields: StreamUpdateFields{Headers: []StreamHeaderUpdateInput{{Name: "X-New", Value: new("v")}}}},
		{name: "a header turned off", fields: StreamUpdateFields{Headers: []StreamHeaderUpdateInput{{Name: "Authorization", Active: new(false)}}}},
		{name: "a header with the value it has", fields: StreamUpdateFields{Headers: []StreamHeaderUpdateInput{{Name: "Authorization", Value: new(streamTestHeader)}}}},
		{
			name: "another address", fields: StreamUpdateFields{StreamSettings: StreamSettings{URL: new("https://new.example/x?token=sent-token")}},
			want: "points it at `https[:]//new.example/...` instead of `https[:]//old.example/...`, so the token and the headers it keeps go to the new address",
		},
		{
			name: "another path of its host", fields: StreamUpdateFields{StreamSettings: StreamSettings{URL: new("https://old.example/other?token=sent-token")}},
			want: "keeps it on `https[:]//old.example` and changes the path or the query it delivers to there",
		},
		{name: "a token", fields: StreamUpdateFields{SecretToken: new(streamTestSent)}, want: "replaces its secret, which this server does not show"},
		{
			name: "a header replaced and one removed",
			fields: StreamUpdateFields{
				Headers: []StreamHeaderUpdateInput{{Name: "Authorization", Value: new(streamTestNewHeader)}}, RemoveHeaders: []string{"x-off"},
			},
			want: "replaces the value of its header `Authorization`, and GitLab keeps the old and the new one in its audit events" +
				" and removes its header `X-Off`, whose value GitLab keeps in its audit events",
		},
		{
			name: "another bucket", stored: aws, fields: StreamUpdateFields{StreamSettings: StreamSettings{BucketName: new("new"), AWSRegion: new("eu-west-1")}},
			want: "changes its bucket_name from `old` to `new`",
		},
		{name: "the region it has, with spaces around it", stored: aws, fields: StreamUpdateFields{StreamSettings: StreamSettings{AWSRegion: new(" eu-west-1 ")}}},
		{
			name: "a log it had none of", stored: gcp, fields: StreamUpdateFields{StreamSettings: StreamSettings{LogID: new("audit")}},
			want: "sets its log_id to `audit`",
		},
		{
			name: "a log emptied", fields: StreamUpdateFields{StreamSettings: StreamSettings{LogID: new("")}},
			stored: map[string]any{"category": "gcp", "config": map[string]any{"googleProjectIdName": "old-project", "clientEmail": "a@b", "logIdName": "own"}},
			want:   "changes its log_id from `own` to `audit-events`",
		},
		{
			name: "another category", stored: aws,
			fields: StreamUpdateFields{Category: new("http"), SecretToken: new(streamTestSent), StreamSettings: StreamSettings{URL: new("https://new.example/x")}},
			want: "changes its category from `aws` to `http` and points it at `https[:]//new.example/...`" +
				" and replaces its secret, which this server does not show",
		},
	}
}

// TestStreamGuard_AsksOnlyWhenTheTrailOrASecretChanges walks the updates of
// [streamGuardCases] with nobody to ask. One that changes neither is written
// and one that does is refused with the question, word for word, before any
// write and with no credential in it.
func TestStreamGuard_AsksOnlyWhenTheTrailOrASecretChanges(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	targets := map[string]string{"group": "group `acme`", "instance": "this GitLab instance"}
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, tt := range streamGuardCases() {
				t.Run(tt.name, func(t *testing.T) {
					var fake streamFake
					client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, tt.stored), "")) }, payload(s.update, s.node(5, tt.stored)))
					fields := tt.fields
					fields.DestinationID = "5"
					_, err := s.doUpdate(t.Context(), client, fields)
					if tt.want == "" {
						if err != nil || len(fake.write) != 1 {
							t.Errorf("error = %v after %d writes, want the call to go out unasked", err, len(fake.write))
						}
						return
					}
					want := "audit_event_stream_update_" + s.name + ": Change where audit event destination 5 in " + targets[s.name] +
						" sends the audit trail, or a secret it sends? This call " + tt.want + "." +
						" Re-send the same call with confirm=true once the user has approved it"
					if err == nil || err.Error() != want || len(fake.write) != 0 {
						t.Fatalf("refusal after %d writes =\n%v\nwant none and\n%s", len(fake.write), err, want)
					}
					assertNoSecret(t, "the question", err.Error())
				})
			}
		})
	}
}

// TestStreamGuard_AConfirmedCall_IsWritten is the way through: with
// confirm=true on the call every update of [streamGuardCases] is written.
func TestStreamGuard_AConfirmedCall_IsWritten(t *testing.T) {
	t.Setenv("GITLAB_MCP_YOLO_MODE", "")
	t.Setenv("AUTOPILOT", "")
	ctx := toolutil.ContextWithRequest(t.Context(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{
		Name: "gitlab_audit_event", Arguments: json.RawMessage(`{"action":"stream_update_group","params":{"destination_id":5,"confirm":true}}`),
	}})
	for _, s := range streamScopes {
		t.Run(s.name, func(t *testing.T) {
			for _, tt := range streamGuardCases() {
				t.Run(tt.name, func(t *testing.T) {
					var fake streamFake
					client := fake.client(t, s, func(int) string { return data(s.page(s.node(5, tt.stored), "")) }, payload(s.update, s.node(5, tt.stored)))
					fields := tt.fields
					fields.DestinationID = "5"
					if _, err := s.doUpdate(ctx, client, fields); err != nil || len(fake.write) != 1 {
						t.Errorf("error = %v after %d writes, want the confirmed call written", err, len(fake.write))
					}
				})
			}
		})
	}
}
