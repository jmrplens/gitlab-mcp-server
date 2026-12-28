// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projects_test.go covers a project's own lifecycle through the server:
// create one with a README, read it, change its description, delete it
// and check what the read answers afterwards. The old suite made these
// calls before nearly every scenario, to build the project that scenario
// stood on, and never as a scenario of their own.

package common

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestProject_Lifecycle_CreateGetUpdateDelete creates a private project on
// every surface, reads it back, changes its description, deletes it and
// checks the read is refused or answers a project marked for deletion. The
// fixture library's deletion is registered behind the server's, for a
// delete that only marked the project.
//
// Replaces: TestMeta_EpicIssues, TestIndividual_PushRules, TestMeta_IssueWorkItems
func TestProject_Lifecycle_CreateGetUpdateDelete(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("proj")

		created := harness.Do[projects.Output](s, actionProjectCreate, map[string]any{
			"name": name, "visibility": "private", "initialize_with_readme": true, "default_branch": fixture.DefaultBranch,
			"repository_object_format": "sha1", "warn_about_potentially_unwanted_characters": false,
		})
		if created.ID == 0 || created.Name != name {
			e.T.Fatalf("project create answered %+v, want a project named %q with an ID", created, name)
		}
		assertSHA1Repository(e, created)
		// The warning is on by default, so off says GitLab read it.
		assertCharacterWarning(e, "project create", created, false)
		e.Defer("project "+created.PathWithNamespace, func(ctx context.Context) error {
			return fixture.DeleteProject(ctx, e.Client(), created.ID, created.PathWithNamespace)
		})
		project := fixture.Project{ID: created.ID, Path: created.PathWithNamespace, Name: created.Name, DefaultBranch: fixture.DefaultBranch}
		params := map[string]any{"project_id": project.IDParam()}

		got := harness.Do[projects.Output](s, actionProjectGet, params)
		if got.ID != created.ID || got.PathWithNamespace != created.PathWithNamespace {
			e.T.Errorf("project get answered %d at %q, want %d at %q", got.ID, got.PathWithNamespace, created.ID, created.PathWithNamespace)
		}

		updated := harness.Do[projects.Output](s, actionProjectUpdate, withParams(params, map[string]any{
			"description": "updated by the e2e suite", "show_diff_preview_in_email": false,
			"warn_about_potentially_unwanted_characters": true, "ci_skip_branch_pipelines_for_mrs": true,
		}))
		if updated.ID != created.ID || updated.Description != "updated by the e2e suite" {
			e.T.Errorf("project update answered %+v, want project %d with the new description", updated, created.ID)
		}
		// On by default, so off says GitLab read a setting client-go does not
		// model.
		if updated.ShowDiffPreviewInEmail == nil || *updated.ShowDiffPreviewInEmail {
			e.T.Errorf("project update answered show_diff_preview_in_email %v, want false", updated.ShowDiffPreviewInEmail)
		}
		assertCharacterWarning(e, "project update", updated, true)
		if e.GitLabAtLeast(19, 4) && (updated.CISkipBranchPipelinesForMRs == nil || !*updated.CISkipBranchPipelinesForMRs) {
			e.T.Errorf("project update answered ci_skip_branch_pipelines_for_mrs %v, want true", updated.CISkipBranchPipelinesForMRs)
		}

		// The delete answers what the instance did: removed it, or marked it
		// for a delayed deletion, which the read afterwards agrees with.
		deleted := harness.Do[projects.DeleteOutput](s, actionProjectDelete, params)
		if deleted.Status != "success" && deleted.Status != "scheduled" {
			e.T.Errorf("project delete answered %+v, want a success or a scheduled deletion", deleted)
		}
		remaining, err := harness.Try[projects.Output](s, actionProjectGet, params)
		switch {
		case err != nil && deleted.Status == "scheduled":
			e.T.Errorf("the delete reported a deletion scheduled on %s, and the read answers: %v", deleted.MarkedForDeletionOn, err)
		case err == nil && remaining.MarkedForDeletionOn == "":
			e.T.Errorf("the project still reads as %+v after its delete, and is not marked for deletion", remaining)
		case err == nil:
			e.T.Logf("the delete marked the project for deletion on %s", remaining.MarkedForDeletionOn)
		}
	})
}

// assertSHA1Repository holds a created project to the object format it asked
// for.
func assertSHA1Repository(e *harness.Env, created projects.Output) {
	e.T.Helper()
	if got := created.RepositoryObjectFormat; got == nil || *got != "sha1" {
		e.T.Errorf("project create answered repository_object_format %v, want sha1", got)
	}
}

// assertCharacterWarning holds what call answered for
// warn_about_potentially_unwanted_characters to the value it was sent.
func assertCharacterWarning(e *harness.Env, call string, out projects.Output, want bool) {
	e.T.Helper()
	if got := out.WarnAboutPotentiallyUnwantedCharacters; got == nil || *got != want {
		e.T.Errorf("%s answered warn_about_potentially_unwanted_characters %v, want %t", call, got, want)
	}
}

// TestProject_CreateWithAvatarAndTopics_UpdateRemovesTheAvatar creates a
// private project on every surface with a generated PNG as its avatar and
// two topics, and removes the avatar again with the update's remove_avatar.
//
// With an avatar the create is a multipart upload, which sends every topic
// under topics[], one field per value; that GitLab read both topics is what
// the create's answer shows.
func TestProject_CreateWithAvatarAndTopics_UpdateRemovesTheAvatar(t *testing.T) {
	e := harness.New(t)
	topics := []string{"e2e-avatar-a", "e2e-avatar-b"}

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("projavatar")

		created := harness.Do[projects.Output](s, actionProjectCreate, map[string]any{
			"name": name, "visibility": "private", "topics": topics,
			"avatar": map[string]any{"filename": "avatar.png", "content_base64": fixture.PNGBase64(e)},
		})
		if created.ID == 0 || created.Name != name {
			e.T.Fatalf("project create answered %+v, want a project named %q with an ID", created, name)
		}
		e.Defer("project "+created.PathWithNamespace, func(ctx context.Context) error {
			return fixture.DeleteProject(ctx, e.Client(), created.ID, created.PathWithNamespace)
		})
		if !strings.Contains(created.AvatarURL, "avatar.png") {
			e.T.Errorf("project create answered the avatar URL %q, want the uploaded avatar.png", created.AvatarURL)
		}
		if got := slices.Sorted(slices.Values(created.Topics)); !slices.Equal(got, topics) {
			e.T.Errorf("project create answered the topics %q, want %q", got, topics)
		}

		project := fixture.Project{ID: created.ID}
		updated := harness.Do[projects.Output](s, actionProjectUpdate, map[string]any{"project_id": project.IDParam(), "remove_avatar": true})
		if updated.ID != created.ID || updated.AvatarURL != "" {
			e.T.Errorf("project update with remove_avatar answered %+v, want project %d with no avatar URL", updated, created.ID)
		}
	})
}

// TestProject_CreateWithPathAlone_GitLabNamesItFromThePath creates a project
// on every surface giving a path and no name. GitLab takes a name, a path or
// both and derives the one left out, which the schema says with an anyOf
// instead of requiring the name (issue 1100), and the handler leaves the name
// out of the request rather than sending it empty.
func TestProject_CreateWithPathAlone_GitLabNamesItFromThePath(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		path := e.Name("bypath")

		created := harness.Do[projects.Output](s, actionProjectCreate, map[string]any{"path": path, "visibility": "private"})
		if created.ID == 0 || created.Path != path {
			e.T.Fatalf("project create answered %+v, want a project at the path %q with an ID", created, path)
		}
		e.Defer("project "+created.PathWithNamespace, func(ctx context.Context) error {
			return fixture.DeleteProject(ctx, e.Client(), created.ID, created.PathWithNamespace)
		})
		if created.Name == "" {
			e.T.Errorf("project create answered no name for %q, want the one GitLab derives from the path", path)
		}
	})
}
