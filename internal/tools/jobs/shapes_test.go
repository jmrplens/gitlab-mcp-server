// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// shapes_test.go exercises the client-go sub-object mirrors and list-option
// helpers added for the 1:1 audit (full nested objects on canonical keys).
package jobs

import (
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestObjectConverters_NilAndEmpty verifies that every sub-object converter
// returns nil for a nil pointer or zero-valued input, exercising the guard
// branches that the success-path tests do not reach.
func TestObjectConverters_NilAndEmpty(t *testing.T) {
	if commitObject(nil) != nil {
		t.Error("commitObject(nil) != nil")
	}
	if pipelineObject(gl.JobPipeline{}) != nil {
		t.Error("pipelineObject(zero) != nil")
	}
	if pipelineInfoObject(nil) != nil {
		t.Error("pipelineInfoObject(nil) != nil")
	}
	if pipelineInfoValueObject(gl.PipelineInfo{}) != nil {
		t.Error("pipelineInfoValueObject(zero) != nil")
	}
	if runnerObject(gl.JobRunner{}) != nil {
		t.Error("runnerObject(zero) != nil")
	}
	if artifactObjects(nil) != nil {
		t.Error("artifactObjects(nil) != nil")
	}
	if artifactsFileObject(gl.JobArtifactsFile{}) != nil {
		t.Error("artifactsFileObject(zero) != nil")
	}
	if userObject(nil, &toolutil.UserCounts{}) != nil {
		t.Error("userObject(nil) != nil")
	}
	if projectObject(nil) != nil {
		t.Error("projectObject(nil) != nil")
	}
	if toolutil.FormatTimePtr(nil) != "" {
		t.Error("toolutil.FormatTimePtr(nil) != \"\"")
	}
}

// TestCommitObject_DocumentedFields verifies that commitObject surfaces the
// documented `commit` sub-object fields (id, short_id, title, author_name,
// author_email, created_at, message) and that fields not documented for the
// job `commit` shape are not retained on the trimmed output type.
func TestCommitObject_DocumentedFields(t *testing.T) {
	now := time.Now()
	out := commitObject(&gl.Commit{
		ID:          "deadbeef",
		ShortID:     "dead",
		Title:       "fix",
		AuthorName:  "Ada",
		AuthorEmail: "ada@example.com",
		CreatedAt:   &now,
		Message:     "fix things",
		// Fields below are not part of the documented job `commit` shape and
		// must not appear on the trimmed CommitObject.
		CommitterName: "Ada",
		ProjectID:     7,
		WebURL:        "https://gitlab.example.com/commit",
	})
	if out == nil {
		t.Fatal("commitObject returned nil for populated commit")
	}
	if out.ID != "deadbeef" || out.ShortID != "dead" || out.Title != "fix" {
		t.Errorf("identity fields = %+v, want deadbeef/dead/fix", out)
	}
	if out.AuthorName != "Ada" || out.AuthorEmail != "ada@example.com" {
		t.Errorf("author fields = %+v, want Ada/ada@example.com", out)
	}
	if out.Message != "fix things" {
		t.Errorf("Message = %q, want %q", out.Message, "fix things")
	}
	if out.CreatedAt == "" {
		t.Error("expected created_at to be formatted")
	}
}

// TestRunnerObject_EachFieldComesFromItsOwn holds the five fields the SDK's
// JobRunner carries to their own source.
//
// Two pairs here are the same type and read alike, a description beside a name
// and an active flag beside a shared one, and the only other test of this
// converter passes a runner carrying an id alone. Swapping either pair
// therefore changed nothing any test could see, on the path every SDK-side job
// answer takes: Cancel, Retry, Erase, KeepArtifacts, Play and the pipeline
// wait all reach it through ToOutput. Each value is distinct, and the two
// flags are driven apart so that one cannot stand in for the other.
func TestRunnerObject_EachFieldComesFromItsOwn(t *testing.T) {
	out := runnerObject(gl.JobRunner{
		ID:          7,
		Description: "shell runner on the build host",
		Active:      true,
		IsShared:    false,
		Name:        "runner-07",
	})
	if out == nil {
		t.Fatal("runnerObject returned nil for a populated runner")
	}
	want := RunnerObject{
		ID:          7,
		Description: "shell runner on the build host",
		Active:      true,
		IsShared:    false,
		Name:        "runner-07",
	}
	if *out != want {
		t.Errorf("runnerObject() = %+v, want %+v", *out, want)
	}

	// The other side of both flags, so neither is held only at its zero.
	flipped := runnerObject(gl.JobRunner{ID: 8, Active: false, IsShared: true})
	if flipped == nil {
		t.Fatal("runnerObject returned nil for a shared, paused runner")
	}
	if flipped.Active || !flipped.IsShared {
		t.Errorf("flags = active %t, shared %t, want false and true", flipped.Active, flipped.IsShared)
	}
}

// TestPipelineInfoObject_FullFields verifies pipelineInfoObject sets the
// optional updated_at/created_at timestamps. Both hold one value here, so
// which lands where is held by TestListBridges_MapsEveryDocumentedField.
func TestPipelineInfoObject_FullFields(t *testing.T) {
	now := time.Now()
	out := pipelineInfoObject(&gl.PipelineInfo{ID: 9, UpdatedAt: &now, CreatedAt: &now})
	if out == nil {
		t.Fatal("pipelineInfoObject returned nil")
	}
	if out.UpdatedAt == "" || out.CreatedAt == "" {
		t.Error("expected pipeline info timestamps to be formatted")
	}
}

// TestArtifactObjects_FullFields verifies artifactObjects maps every entry of a
// job's artifacts array.
func TestArtifactObjects_FullFields(t *testing.T) {
	out := artifactObjects([]gl.JobArtifact{
		{FileType: "archive", Filename: "artifacts.zip", Size: 10, FileFormat: "zip"},
	})
	if len(out) != 1 || out[0].Filename != "artifacts.zip" || out[0].Size != 10 {
		t.Errorf("artifactObjects = %+v, want one zip entry", out)
	}
}

// TestArtifactsFileObject_FullFields verifies artifactsFileObject maps a
// populated artifacts_file object.
func TestArtifactsFileObject_FullFields(t *testing.T) {
	out := artifactsFileObject(gl.JobArtifactsFile{Filename: "a.zip", Size: 5})
	if out == nil || out.Filename != "a.zip" || out.Size != 5 {
		t.Errorf("artifactsFileObject = %+v, want a.zip/5", out)
	}
}

// TestProjectObject_DocumentedField verifies projectObject surfaces the single
// documented `project` sub-object field (ci_job_token_scope_enabled).
func TestProjectObject_DocumentedField(t *testing.T) {
	out := projectObject(&gl.Project{ID: 1, Name: "demo", CIJobTokenScopeEnabled: true})
	if out == nil || !out.CIJobTokenScopeEnabled {
		t.Errorf("projectObject = %+v, want ci_job_token_scope_enabled true", out)
	}
}

// TestUserObject_DocumentedFields verifies userObject publishes every key
// API::Entities::User sends on a job's user: each one client-go's User
// models, read from it, and the three counts, read from the extra the
// capture held.
func TestUserObject_DocumentedFields(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	followers, following, followed := int64(7), int64(3), true
	out := userObject(&gl.User{
		ID: 2, Name: "Ada", Username: "ada", State: "active", Locked: true,
		AvatarURL: "http://a", WebURL: "http://w", CreatedAt: &now,
		Bio: "b", Bot: true, Location: "loc", PublicEmail: "e@x", Linkedin: "li",
		Twitter: "tw", Discord: "dc", WebsiteURL: "site", Github: "gh",
		JobTitle: "jt", Pronouns: "they", Organization: "org",
		WorkInformation: "wi", LocalTime: "10:00 AM",
	}, &toolutil.UserCounts{Followers: &followers, Following: &following, IsFollowed: &followed})
	if out == nil {
		t.Fatal("userObject returned nil")
	}
	want := UserObject{
		ID: 2, Name: "Ada", Username: "ada", State: "active", Locked: true,
		AvatarURL: "http://a", WebURL: "http://w", CreatedAt: "2026-01-02T03:04:05Z",
		Bio: "b", Bot: true, Location: "loc", PublicEmail: "e@x", Linkedin: "li",
		Twitter: "tw", Discord: "dc", WebsiteURL: "site", GitHub: "gh",
		JobTitle: "jt", Pronouns: "they", Organization: "org",
		WorkInformation: "wi", LocalTime: "10:00 AM",
		Followers: &followers, Following: &following, IsFollowed: &followed,
	}
	if *out != want {
		t.Errorf("userObject = %+v, want %+v", *out, want)
	}
}

// TestUserObject_NoExtra_LeavesTheCountsUnset verifies a user whose answer
// carried no counts, or a nil extra, publishes none rather than zero.
func TestUserObject_NoExtra_LeavesTheCountsUnset(t *testing.T) {
	for name, extra := range map[string]*toolutil.UserCounts{"nil extra": nil, "empty extra": {}} {
		t.Run(name, func(t *testing.T) {
			out := userObject(&gl.User{ID: 2}, extra)
			if out.Followers != nil || out.Following != nil || out.IsFollowed != nil {
				t.Errorf("counts = %v, %v, %v, want all nil", out.Followers, out.Following, out.IsFollowed)
			}
		})
	}
}

// TestPipelineInfoObject_TrimmedFields verifies pipelineInfoObject drops the
// non-documented iid/source/name fields while keeping the documented bridge
// pipeline fields.
func TestPipelineInfoObject_TrimmedFields(t *testing.T) {
	out := pipelineInfoObject(&gl.PipelineInfo{
		ID: 5, ProjectID: 1, Status: "pending", Ref: "main",
		SHA: "abc", WebURL: "http://p", IID: 9, Source: "push", Name: "n",
	})
	if out == nil {
		t.Fatal("pipelineInfoObject returned nil")
	}
	if out.ID != 5 || out.ProjectID != 1 || out.Status != "pending" ||
		out.Ref != "main" || out.SHA != "abc" || out.WebURL != "http://p" {
		t.Errorf("documented fields = %+v", out)
	}
}

// TestScopeStates_EmptyAndPopulated verifies scopeStates is nil for an empty
// filter and maps status strings to BuildStateValue otherwise.
func TestScopeStates_EmptyAndPopulated(t *testing.T) {
	if empty := scopeStates(nil); empty != nil {
		t.Errorf("scopeStates(nil) = %v, want nil", *empty)
	}

	populated := scopeStates([]string{"failed", "success"})
	if populated == nil || len(*populated) != 2 {
		t.Fatalf("scopeStates() = %v, want 2 entries", populated)
	}
	if (*populated)[0] != gl.BuildStateValue("failed") {
		t.Errorf("scopeStates()[0] = %q, want failed", (*populated)[0])
	}
}
