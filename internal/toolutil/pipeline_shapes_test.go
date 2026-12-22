// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// pipeline_shapes_test.go contains unit tests for the shared pipeline-shape
// converters exposed by toolutil. The previous per-package tests were
// retained by deleting the local shapes.go definitions; this file replaces
// the shared unit-test surface so future regressions in any consumer
// (mergerequests, mergetrains, deploymentmergerequests) are caught from
// the canonical home.
package toolutil

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestNewBasicUserOutput pins the basic-user conversion (nil-on-nil + full
// field coverage when populated).
func TestNewBasicUserOutput(t *testing.T) {
	if got := NewBasicUserOutput(nil); got != nil {
		t.Errorf("nil basic user must return nil, got %+v", got)
	}
	got := NewBasicUserOutput(&gl.BasicUser{
		ID: 7, Username: "u", Name: "U", State: "active",
		AvatarURL: "av", WebURL: "w", CreatedAt: new(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	if got == nil || got.ID != 7 || got.Username != "u" || got.Name != "U" || got.State != "active" ||
		got.AvatarURL != "av" || got.WebURL != "w" {
		t.Errorf("populated basic user: %+v", got)
	}
	// UserBasic sends no created_at, so the one client-go decoded from a
	// richer entity is not published under a UserBasic property.
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(raw), "created_at") {
		t.Errorf("basic user publishes created_at: %s", raw)
	}
}

// TestNewMergeRequestAuthorOutput pins the merge request author conversion:
// nil on nil, the UserBasic keys client-go models, and no created_at.
func TestNewMergeRequestAuthorOutput(t *testing.T) {
	if got := NewMergeRequestAuthorOutput(nil); got != nil {
		t.Errorf("nil author must return nil, got %+v", got)
	}
	got := NewMergeRequestAuthorOutput(&gl.BasicUser{
		ID: 7, Username: "u", Name: "U", State: "active",
		AvatarURL: "av", WebURL: "w", CreatedAt: new(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)),
	})
	want := MergeRequestAuthorOutput{ID: 7, Username: "u", Name: "U", State: "active", AvatarURL: "av", WebURL: "w"}
	if got == nil || *got != want {
		t.Errorf("NewMergeRequestAuthorOutput = %+v, want %+v", got, want)
	}
}

// TestNewBasicUserOutputs pins the slice converter (skip-nil + nil-on-empty).
func TestNewBasicUserOutputs(t *testing.T) {
	if got := NewBasicUserOutputs(nil); got != nil {
		t.Errorf("nil slice must return nil, got %+v", got)
	}
	if got := NewBasicUserOutputs([]*gl.BasicUser{}); got != nil {
		t.Errorf("empty slice must return nil, got %+v", got)
	}
	if got := NewBasicUserOutputs([]*gl.BasicUser{nil, nil}); got != nil {
		t.Errorf("all-nil slice must return nil, not an empty list, got %+v", got)
	}
	got := NewBasicUserOutputs([]*gl.BasicUser{
		nil,
		{ID: 1, Username: "a"},
		nil,
		{ID: 2, Username: "b"},
	})
	if got == nil || len(got) != 2 || got[0].ID != 1 || got[1].ID != 2 {
		t.Errorf("slice with nil elements: %+v", got)
	}
}

// TestNewPipelineDetailedStatusIllustrationOutput pins the nil-on-empty
// contract of the illustration constructor. The function is currently
// unreachable from production code (NewPipelineDetailedStatusOutput inlines
// the same conversion because the SDK exposes Illustration as a value type,
// not a pointer) but is kept for forward compatibility, so it must be
// exercised directly to stay covered.
func TestNewPipelineDetailedStatusIllustrationOutput(t *testing.T) {
	if got := NewPipelineDetailedStatusIllustrationOutput(""); got != nil {
		t.Errorf("empty image must return nil, got %+v", got)
	}
	got := NewPipelineDetailedStatusIllustrationOutput("icon.svg")
	if got == nil || got.Image != "icon.svg" {
		t.Errorf("NewPipelineDetailedStatusIllustrationOutput(%q) = %+v, want Image=icon.svg", "icon.svg", got)
	}
}

// TestNewPipelineDetailedStatusOutput pins the detailed-status conversion
// including the nested illustration image handling.
func TestNewPipelineDetailedStatusOutput(t *testing.T) {
	if got := NewPipelineDetailedStatusOutput(nil); got != nil {
		t.Errorf("nil detailed status must return nil, got %+v", got)
	}
	got := NewPipelineDetailedStatusOutput(&gl.DetailedStatus{
		Icon: "i", Text: "t", Label: "l", Group: "g",
		Tooltip: "tip", HasDetails: true, DetailsPath: "/p", Favicon: "f",
		Illustration: gl.DetailedStatusIllustration{Image: "img.png"},
	})
	if got == nil || got.Icon != "i" || got.Label != "l" || got.Group != "g" ||
		got.Illustration == nil || got.Illustration.Image != "img.png" {
		t.Errorf("populated detailed status: %+v", got)
	}
	// Empty illustration image must NOT surface a nested illustration object.
	got = NewPipelineDetailedStatusOutput(&gl.DetailedStatus{Label: "x"})
	if got == nil || got.Illustration != nil {
		t.Errorf("empty illustration: %+v", got)
	}
}

// TestNewPipelineOutput pins the pipeline conversion (nil-on-nil + full field
// coverage when populated, including the typed PipelineSource).
func TestNewPipelineOutput(t *testing.T) {
	if got := NewPipelineOutput(nil, nil); got != nil {
		t.Errorf("nil pipeline must return nil, got %+v", got)
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	got := NewPipelineOutput(&gl.Pipeline{
		ID: 200, IID: 3, ProjectID: 1, Status: "success",
		Source: "push", Ref: "main", Name: "Build", SHA: "deadbeef", BeforeSHA: "cafe",
		Tag: false, Archived: true, YamlErrors: "none",
		User: &gl.BasicUser{
			ID: 1, Username: "admin", Name: "Admin",
			State: "active", AvatarURL: "https://gl/a.png", WebURL: "https://gl/admin",
			CreatedAt: &now,
		},
		UpdatedAt: &now, CreatedAt: &now, StartedAt: &now, FinishedAt: &now, CommittedAt: &now,
		Duration: 60, QueuedDuration: 5, Coverage: "90", WebURL: "https://gl/pipe/200",
		DetailedStatus: &gl.DetailedStatus{Label: "passed", Illustration: gl.DetailedStatusIllustration{Image: "img.png"}},
	}, &PipelineMeasures{Duration: new(int64(60)), QueuedDuration: new(int64(5))})
	if got == nil {
		t.Fatal("populated pipeline returned nil")
	}
	if got.ID != 200 || got.IID != 3 || got.Source != "push" || got.SHA != "deadbeef" {
		t.Errorf("pipeline scalar mismatch: %+v", got)
	}
	if got.User == nil || got.User.Username != "admin" {
		t.Errorf("pipeline.user mismatch: %+v", got.User)
	}
	if got.UpdatedAt == "" || got.CreatedAt == "" || got.StartedAt == "" ||
		got.FinishedAt == "" || got.CommittedAt == "" {
		t.Errorf("pipeline timestamp fields should be formatted RFC 3339: %+v", got)
	}
	if got.DetailedStatus == nil || got.DetailedStatus.Illustration == nil ||
		got.DetailedStatus.Illustration.Image != "img.png" {
		t.Errorf("pipeline.detailed_status.illustration: %+v", got.DetailedStatus)
	}
	if got.Coverage != "90" || got.WebURL != "https://gl/pipe/200" {
		t.Errorf("pipeline scalars mismatch: %+v", got)
	}
}

// TestNewPipelineOutput_Archived_IsTheOneClientGoDecoded verifies a head
// pipeline publishes whether it is archived from gl.Pipeline, which models it
// since client-go v3.36.0, and does not take the flag beside it for it.
func TestNewPipelineOutput_Archived_IsTheOneClientGoDecoded(t *testing.T) {
	for _, archived := range []bool{true, false} {
		t.Run(strconv.FormatBool(archived), func(t *testing.T) {
			got := NewPipelineOutput(&gl.Pipeline{ID: 202, Archived: archived, Tag: !archived}, nil)
			if got.Archived != archived || got.Tag == archived {
				t.Errorf("archived = %v and tag = %v, want %v and %v as client-go decoded them", got.Archived, got.Tag, archived, !archived)
			}
		})
	}
}

// TestNewPipelineOutput_Durations_AreTheMeasuresNotTheSDKs verifies the
// durations come from the measures the captured answer carried, and that a
// pipeline the capture held no object for publishes none rather than the
// zeros client-go decoded.
func TestNewPipelineOutput_Durations_AreTheMeasuresNotTheSDKs(t *testing.T) {
	sdk := &gl.Pipeline{ID: 201, Duration: 99, QueuedDuration: 98}
	got := NewPipelineOutput(sdk, &PipelineMeasures{Duration: new(int64(60)), QueuedDuration: new(int64(5))})
	if got.Duration == nil || *got.Duration != 60 || got.QueuedDuration == nil || *got.QueuedDuration != 5 {
		t.Errorf("pipeline measures: duration %v, queued %v, want 60 and 5", got.Duration, got.QueuedDuration)
	}
	unmeasured := NewPipelineOutput(sdk, nil)
	if unmeasured == nil || unmeasured.Duration != nil || unmeasured.QueuedDuration != nil {
		t.Errorf("pipeline with no measures = %+v, want no durations", unmeasured)
	}
}

// TestPipelineOutputJSONTags pins the on-wire JSON keys. Any change to the
// tag set is a breaking change for MCP consumers. PipelineOutput uses
// `omitempty` only on pointer / time fields; scalar fields (id, iid, status,
// source, ref, sha, before_sha, coverage, tag, archived, yaml_errors,
// web_url) are always serialized. Pointer fields (User, DetailedStatus, Duration,
// QueuedDuration) and string-form timestamps use omitempty, and no name is
// published, since API::Entities::Ci::Pipeline does not send one.
func TestPipelineOutputJSONTags(t *testing.T) {
	raw, err := json.Marshal(&PipelineOutput{
		ID: 1, IID: 1, ProjectID: 1, Status: "success",
		Source: "push", Ref: "main", SHA: "x", BeforeSHA: "y",
		WebURL: "w",
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, key := range []string{
		`"id":1`, `"iid":1`, `"project_id":1`, `"status":"success"`,
		`"source":"push"`, `"ref":"main"`, `"web_url":"w"`,
		`"sha":"x"`, `"before_sha":"y"`,
		`"tag":false`, `"archived":false`,
		`"coverage":""`, `"yaml_errors":""`,
	} {
		t.Run(key, func(t *testing.T) {
			if !strings.Contains(string(raw), key) {
				t.Errorf("PipelineOutput JSON missing %q: %s", key, raw)
			}
		})
	}
	// Pointer + time fields use omitempty and must NOT appear when empty. The
	// two durations are pointers since GitLab measures a pipeline that never
	// ran as null rather than as zero seconds.
	for _, key := range []string{`"name"`, `"user"`, `"updated_at"`, `"created_at"`, `"started_at"`, `"finished_at"`, `"committed_at"`, `"detailed_status"`, `"duration"`, `"queued_duration"`} {
		t.Run(key, func(t *testing.T) {
			if strings.Contains(string(raw), key) {
				t.Errorf("PipelineOutput JSON should omit empty %q: %s", key, raw)
			}
		})
	}
}

// TestNewLastPipelineOutput pins the commit last_pipeline conversion:
// nil-on-nil, full field mirror, and String()-formatted timestamps only when
// present (preserving the historical commit-payload format).
func TestNewLastPipelineOutput(t *testing.T) {
	if got := NewLastPipelineOutput(nil); got != nil {
		t.Fatalf("NewLastPipelineOutput(nil) = %+v, want nil", got)
	}

	created := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	updated := time.Date(2026, 5, 7, 1, 2, 3, 0, time.UTC)
	got := NewLastPipelineOutput(&gl.PipelineInfo{
		ID: 12, IID: 3, ProjectID: 9, Status: "success", Source: "push",
		Ref: "main", SHA: "abc123", Name: "build", WebURL: "https://example.com/p/12",
		CreatedAt: &created, UpdatedAt: &updated,
	})
	want := &LastPipelineOutput{
		ID: 12, IID: 3, ProjectID: 9, Status: "success", Source: "push",
		Ref: "main", SHA: "abc123", Name: "build", WebURL: "https://example.com/p/12",
		CreatedAt: created.String(), UpdatedAt: updated.String(),
	}
	if got == nil || *got != *want {
		t.Errorf("NewLastPipelineOutput = %+v, want %+v", got, want)
	}

	noDates := NewLastPipelineOutput(&gl.PipelineInfo{ID: 13})
	if noDates == nil || noDates.CreatedAt != "" || noDates.UpdatedAt != "" {
		t.Errorf("NewLastPipelineOutput without timestamps = %+v, want empty created/updated", noDates)
	}
}
