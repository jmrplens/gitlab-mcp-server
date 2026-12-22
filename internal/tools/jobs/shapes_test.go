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
	if pipelineObject(gl.JobPipeline{}, &toolutil.JobPipelineExtra{IID: 1}) != nil {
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

// TestCommitObject_PublishesEveryKeyOfTheCommitEntity verifies that
// commitObject publishes every key ::API::Entities::Commit sends on a job's
// commit, each from the gl.Commit field of its own name. Each value is
// distinct, the three instants included, so a swap of two fields shows.
func TestCommitObject_PublishesEveryKeyOfTheCommitEntity(t *testing.T) {
	created := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	authored := time.Date(2026, 1, 1, 1, 1, 1, 0, time.UTC)
	committed := time.Date(2026, 1, 3, 3, 3, 3, 0, time.UTC)
	out := commitObject(&gl.Commit{
		ID:               "deadbeef",
		ShortID:          "dead",
		CreatedAt:        &created,
		ParentIDs:        []string{"cafe"},
		Title:            "fix",
		Message:          "fix things",
		AuthorName:       "Ada",
		AuthorEmail:      "ada@example.com",
		AuthoredDate:     &authored,
		CommitterName:    "Grace",
		CommitterEmail:   "grace@example.com",
		CommittedDate:    &committed,
		Trailers:         map[string]string{"Signed-off-by": "Ada"},
		ExtendedTrailers: map[string][]string{"Signed-off-by": {"Ada"}},
		WebURL:           "https://gitlab.example.com/commit",
		// ProjectID is not a key of the entity a job renders its commit with.
		ProjectID: 7,
	})
	if out == nil {
		t.Fatal("commitObject returned nil for populated commit")
	}
	if out.ID != "deadbeef" || out.ShortID != "dead" || out.Title != "fix" || out.Message != "fix things" {
		t.Errorf("identity fields = %+v, want deadbeef/dead/fix/fix things", out)
	}
	if out.AuthorName != "Ada" || out.AuthorEmail != "ada@example.com" || out.AuthoredDate != "2026-01-01T01:01:01Z" {
		t.Errorf("author fields = %q %q %q, want Ada, ada@example.com, 2026-01-01T01:01:01Z", out.AuthorName, out.AuthorEmail, out.AuthoredDate)
	}
	if out.CommitterName != "Grace" || out.CommitterEmail != "grace@example.com" || out.CommittedDate != "2026-01-03T03:03:03Z" {
		t.Errorf("committer fields = %q %q %q, want Grace, grace@example.com, 2026-01-03T03:03:03Z", out.CommitterName, out.CommitterEmail, out.CommittedDate)
	}
	if out.CreatedAt != "2026-01-02T03:04:05Z" {
		t.Errorf("CreatedAt = %q, want 2026-01-02T03:04:05Z", out.CreatedAt)
	}
	if len(out.ParentIDs) != 1 || out.ParentIDs[0] != "cafe" {
		t.Errorf("ParentIDs = %v, want [cafe]", out.ParentIDs)
	}
	if out.Trailers["Signed-off-by"] != "Ada" || len(out.ExtendedTrailers["Signed-off-by"]) != 1 {
		t.Errorf("trailers = %v / %v, want the Signed-off-by trailer in both", out.Trailers, out.ExtendedTrailers)
	}
	if out.WebURL != "https://gitlab.example.com/commit" {
		t.Errorf("WebURL = %q, want the commit's URL", out.WebURL)
	}
}

// TestPipelineObject_ReadsThePipelineBasicKeysFromTheExtra verifies that
// pipelineObject takes the keys gl.JobPipeline models from it and the rest of
// PipelineBasic from the extra the capture held, and leaves those empty for a
// job whose answer carried no extra.
func TestPipelineObject_ReadsThePipelineBasicKeysFromTheExtra(t *testing.T) {
	created := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 2, 2, 0, 0, 0, 0, time.UTC)
	p := gl.JobPipeline{ID: 9, ProjectID: 3, Ref: "main", Sha: "abc", Status: "success"}
	out := pipelineObject(p, &toolutil.JobPipelineExtra{
		IID: 4, Source: "push", CreatedAt: &created, UpdatedAt: &updated, WebURL: "https://gitlab.example.com/p/9",
	})
	want := PipelineObject{
		ID: 9, IID: 4, ProjectID: 3, SHA: "abc", Ref: "main", Status: "success", Source: "push",
		CreatedAt: "2026-02-01T00:00:00Z", UpdatedAt: "2026-02-02T00:00:00Z", WebURL: "https://gitlab.example.com/p/9",
	}
	if out == nil || *out != want {
		t.Errorf("pipelineObject() = %+v, want %+v", out, want)
	}
	bare := pipelineObject(p, nil)
	if bare == nil || *bare != (PipelineObject{ID: 9, ProjectID: 3, SHA: "abc", Ref: "main", Status: "success"}) {
		t.Errorf("pipelineObject(nil extra) = %+v, want the five keys gl.JobPipeline models", bare)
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

// TestProjectObject_PublishesTheBlockAndTheProjectIdentity verifies
// projectObject publishes the key of a job's one-key project block and the
// keys ProjectIdentity sends on a runner's jobs, each from its own field.
func TestProjectObject_PublishesTheBlockAndTheProjectIdentity(t *testing.T) {
	created := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	out := projectObject(&gl.Project{
		ID: 1, Description: "a demo", Name: "demo", NameWithNamespace: "Group / demo",
		Path: "demo-path", PathWithNamespace: "group/demo-path", CreatedAt: &created,
		CIJobTokenScopeEnabled: true,
	})
	want := ProjectObject{
		ID: 1, Description: "a demo", Name: "demo", NameWithNamespace: "Group / demo",
		Path: "demo-path", PathWithNamespace: "group/demo-path", CreatedAt: "2026-03-01T00:00:00Z",
		CIJobTokenScopeEnabled: true,
	}
	if out == nil || *out != want {
		t.Errorf("projectObject = %+v, want %+v", out, want)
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
