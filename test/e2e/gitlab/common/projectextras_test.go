// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectextras_test.go covers the project actions that reach beyond the
// project itself: sharing it with a group, its avatar, its restore after
// a delete, its transfer to another namespace and back, its creation on
// another user's behalf, and the fork relation between two projects that
// were never forked.

package common

import (
	"context"
	"strings"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/projects"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// assertSkippedGroupsAreLeftOut lists the groups a project belongs to and is
// shared with, which are owner and invited, and holds skip_groups to leaving
// out every group it names and not the last one alone.
func assertSkippedGroupsAreLeftOut(e *harness.Env, s *harness.Session, project fixture.Project, owner, invited fixture.Group) {
	e.T.Helper()
	params := map[string]any{"project_id": project.IDParam(), "with_shared": true}
	all := projectGroupIDs(harness.Do[projects.ListProjectGroupsOutput](s, actionProjectListGroups, params).Groups)
	if !containsID(all, owner.ID) || !containsID(all, invited.ID) {
		e.T.Errorf("the project's groups %v do not hold its own %d and the invited %d", all, owner.ID, invited.ID)
	}
	left := projectGroupIDs(harness.Do[projects.ListProjectGroupsOutput](s, actionProjectListGroups, withParams(params, map[string]any{
		"skip_groups": []int64{owner.ID, invited.ID},
	})).Groups)
	if containsID(left, owner.ID) || containsID(left, invited.ID) {
		e.T.Errorf("the project's groups without %d and %d still hold one: %v", owner.ID, invited.ID, left)
	}
}

// TestProjectSharing_WithGroup_ListsAndRemoves shares a project of each
// surface's own with a group of its own as a Developer, finds the group in
// the invited listing, alone and among both relations, leaves it out of the
// project's groups together with the group the project is in, and removes the
// share.
//
// Replaces: TestMeta_ProjectGroupSharing
func TestProjectSharing_WithGroup_ListsAndRemoves(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		owner := fixture.NewGroup(e, fixture.WithGroupNamePrefix("inviter"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("shared"), fixture.InGroup(owner))
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("invitee"))
		params := map[string]any{"project_id": project.IDParam()}

		shared := harness.Do[projects.ShareProjectOutput](s, actionProjectShareWithGroup, withParams(params, map[string]any{
			"group_id": group.ID, "group_access": int64(gl.DeveloperPermissions),
		}))
		if shared.GroupID != group.ID {
			e.T.Errorf("share_with_group answered %+v, want the share with group %d", shared, group.ID)
		}
		invited := harness.Do[projects.ListProjectGroupsOutput](s, actionProjectListInvitedGroups, params)
		if !containsID(projectGroupIDs(invited.Groups), group.ID) {
			e.T.Errorf("the invited groups %v do not hold group %d", projectGroupIDs(invited.Groups), group.ID)
		}
		// Both relations reach GitLab: under a key it reads once, the second
		// alone would, and this group is invited by the first.
		either := harness.Do[projects.ListProjectGroupsOutput](s, actionProjectListInvitedGroups, withParams(params, map[string]any{
			"relation": []string{"direct", "inherited"},
		}))
		if !containsID(projectGroupIDs(either.Groups), group.ID) {
			e.T.Errorf("the groups invited directly or through a parent %v do not hold group %d", projectGroupIDs(either.Groups), group.ID)
		}
		assertSkippedGroupsAreLeftOut(e, s, project, owner, group)

		harness.DoVoid(s, actionProjectDeleteSharedGroup, withParams(params, map[string]any{"group_id": group.ID}))
		remaining := harness.Do[projects.ListProjectGroupsOutput](s, actionProjectListInvitedGroups, params)
		if containsID(projectGroupIDs(remaining.Groups), group.ID) {
			e.T.Errorf("the invited groups still hold group %d after the share was removed", group.ID)
		}
	})
}

// TestProjectAvatar_UploadAndDownload_RoundTrips uploads a generated PNG
// as the avatar of a project of each surface's own and downloads it back.
//
// Replaces: TestMeta_ProjectAvatar
func TestProjectAvatar_UploadAndDownload_RoundTrips(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("avatar"))
		params := map[string]any{"project_id": project.IDParam()}

		uploaded := harness.Do[projects.Output](s, actionProjectUploadAvatar, withParams(params, map[string]any{
			"filename": "avatar.png", "content_base64": fixture.PNGBase64(e),
		}))
		if uploaded.ID != project.ID || uploaded.AvatarURL == "" {
			e.T.Errorf("upload_avatar answered %+v, want project %d with an avatar URL", uploaded, project.ID)
		}

		downloaded := harness.Do[projects.DownloadAvatarOutput](s, actionProjectDownloadAvatar, params)
		if downloaded.SizeBytes == 0 || downloaded.ContentBase64 == "" {
			e.T.Errorf("download_avatar answered %d bytes and %d characters of content, want the image back", downloaded.SizeBytes, len(downloaded.ContentBase64))
		}
	})
}

// TestProjectRestore_AfterDelete_ReturnsTheProject deletes a project of
// each surface's own, which an instance with delayed deletion only marks,
// and restores it. An instance that removed it at once has nothing to
// restore, and says so by a delete that was not scheduled.
//
// Replaces: TestMeta_ProjectRestore
func TestProjectRestore_AfterDelete_ReturnsTheProject(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("restore"))
		project := fixture.NewProject(e, fixture.WithNamePrefix("restore"), fixture.InGroup(group))
		params := map[string]any{"project_id": project.IDParam()}

		deleted := harness.Do[projects.DeleteOutput](s, actionProjectDelete, params)
		if deleted.Status != "scheduled" {
			e.Skipf("the delete answered %q rather than a scheduled deletion, so this instance removes projects at once and there is nothing to restore", deleted.Status)
		}

		restored := harness.Do[projects.Output](s, actionProjectRestore, params)
		if restored.ID != project.ID || restored.MarkedForDeletionOn != "" {
			e.T.Errorf("restore answered %+v, want project %d no longer marked for deletion", restored, project.ID)
		}
	})
}

// TestProjectTransfer_ToAGroupAndBack_MovesTheNamespace transfers a
// personal project of each surface's own into a group of its own and back
// into the run user's namespace.
//
// GitLab 19.4 applies a transfer in the background and the action waits for
// it, so each answer must show the move landed: a queued answer means the
// handler never saw a move GitLab applied, which is the defect this scenario
// exists to catch, and a test that accepted it would stay green against a
// handler that waits out its whole bound on every call. That holds only when
// the move can land inside the action's 45 seconds. An empty project moves in
// seconds once its worker runs, but a busy instance makes the worker wait its
// turn first (99 seconds for a group on the licensed run of 19.4.1), so
// Sidekiq's queues are drained before each transfer and the failure says
// whether they drained. The project is then read back with project.get,
// independently of the action's own read, until GitLab holds it under the
// destination. On 19.3 and older the answer comes after the move and both hold
// at once.
//
// Replaces: TestMeta_ProjectTransfer
func TestProjectTransfer_ToAGroupAndBack_MovesTheNamespace(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("moving"))
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("destination"))

		transferProjectAndWait(e, s, project, group.Path)
		transferProjectAndWait(e, s, project, e.Runtime().Username)
	})
}

// transferProjectAndWait transfers a project into a namespace, holds the
// answer to a move that landed, and reads the project back until GitLab holds
// it there.
func transferProjectAndWait(e *harness.Env, s *harness.Session, project fixture.Project, namespace string) {
	e.T.Helper()
	params := map[string]any{"project_id": project.IDParam()}
	under := namespace + "/"

	drained := fixture.DrainSidekiqWithin(e.Ctx, e.Client(), transferDrainWait)
	// GitLab moves the project before it closes the transfer on the project's
	// namespace, and until then refuses the next one with "Unable to initiate
	// transfer. The project may already have a transfer in progress." The
	// transfer back is sent right after project.get has seen the first move,
	// so it can land in that window, which it did on 19.4.1-ee. GitLab's own
	// troubleshooting page answers that refusal with a retry, and so does this.
	moved := harness.Eventually[projects.TransferOutput](s, actionProjectTransfer,
		withParams(params, map[string]any{"namespace": namespace}), transferRetryInterval, transferRetryWait,
		func(out projects.TransferOutput) bool { return out.ID == project.ID })
	if moved.ID != project.ID || moved.TransferQueued || !strings.HasPrefix(moved.PathWithNamespace, under) {
		e.T.Errorf("the transfer to %q answered %+v, want project %d applied under %q (Sidekiq drained before it: %t)", namespace, moved, project.ID, under, drained)
	}

	stored := harness.Eventually[projects.Output](s, actionProjectGet, params, 2*time.Second, 90*time.Second,
		func(out projects.Output) bool { return strings.HasPrefix(out.PathWithNamespace, under) })
	if stored.ID != project.ID {
		e.T.Errorf("project.get after the transfer to %q answered project %d, want %d", namespace, stored.ID, project.ID)
	}
}

// npmScopeTransferReason is the reason GitLab records when its transfer
// worker refuses to move a project holding an npm package scoped to the old
// top-level namespace into another one
// (Projects::TransferService#transfer).
const npmScopeTransferReason = "Root namespace can't be updated if the project has NPM packages scoped to the current root level namespace."

// TestProjectTransfer_NpmPackageOfTheOldTopLevelGroup_AnswersGitLabsReason
// moves a project of each surface's own, holding an npm package scoped to its
// top-level group, into another top-level group. GitLab accepts the transfer
// and its worker then refuses it, since the package would be left scoped to a
// namespace the project no longer sits under, so the move fails in the
// background and the only report is a to-do item. From 19.5 the item carries
// GitLab's reason, and the action's error quotes it ahead of the hint; the
// project stays where it was, which project.get confirms.
//
// It is the background failure a Docker instance can make on demand: the
// other checks the worker alone runs need a project pending deletion whose
// record is gone, or container registry tags, and the name and path check runs
// with the request from 19.5.
func TestProjectTransfer_NpmPackageOfTheOldTopLevelGroup_AnswersGitLabsReason(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.GitLabAtLeast(19, 5)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		source := fixture.NewGroup(e, fixture.WithGroupNamePrefix("npmsource"))
		project := fixture.NewProject(e, fixture.InGroup(source), fixture.WithNamePrefix("npmscoped"))
		fixture.NewNpmPackage(e, project, source.Path)
		destination := fixture.NewGroup(e, fixture.WithGroupNamePrefix("npmdestination"))
		params := map[string]any{"project_id": project.IDParam()}

		drained := fixture.DrainSidekiqWithin(e.Ctx, e.Client(), transferDrainWait)
		text := harness.ExpectToolError(s, actionProjectTransfer,
			withParams(params, map[string]any{"namespace": destination.Path}), npmScopeTransferReason)
		reason, suggestion := strings.Index(text, npmScopeTransferReason), strings.Index(text, "Suggestion:")
		if reason < 0 || suggestion < reason {
			e.T.Errorf("the failed transfer answered %q, want GitLab's reason ahead of the suggestion (Sidekiq drained before it: %t)", text, drained)
		}

		stored := harness.Do[projects.Output](s, actionProjectGet, params)
		if stored.PathWithNamespace != project.Path {
			e.T.Errorf("project.get after the failed transfer answered %q, want the project still at %q", stored.PathWithNamespace, project.Path)
		}
	})
}

// transferDrainWait bounds the drain before each transfer of the project and
// group scenarios: long enough for a licensed instance to work off what the
// scenarios before it queued, which took more than a minute and a half on
// 19.4.1, and short enough that a queue that never empties fails the scenario
// rather than holding the package until its timeout.
const transferDrainWait = 3 * time.Minute

// transferRetryInterval and transferRetryWait bound how long a transfer is
// resent while GitLab still holds the previous one open on the namespace.
// The window is the tail of a move already applied, so it is seconds; a
// refusal that outlasts the wait is a transfer that did not close, and the
// failure names GitLab's last answer.
const (
	transferRetryInterval = 5 * time.Second
	transferRetryWait     = 90 * time.Second
)

// TestProjectCreateForUser_Admin_PlacesItInTheUsersNamespace creates a
// project on behalf of a disposable user, on every surface, and reads the
// namespace off the answer.
//
// Replaces: TestMeta_ProjectCreateForUser
func TestProjectCreateForUser_Admin_PlacesItInTheUsersNamespace(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		user := fixture.NewUser(e, "owner")
		name := e.Name("foruser")

		created := harness.Do[projects.Output](s, actionProjectCreateForUser, map[string]any{
			"user_id": user.ID, "name": name, "visibility": "private",
		})
		if created.ID == 0 || !strings.HasPrefix(created.PathWithNamespace, user.Username+"/") {
			e.T.Fatalf("create_for_user answered %+v, want a project under %q with an ID", created, user.Username)
		}
		// The user's deletion, registered before this, takes the project
		// with it; a deletion of the project's own runs first and says so on
		// its own line when it fails.
		e.Defer("project "+created.PathWithNamespace, func(ctx context.Context) error {
			return fixture.DeleteProject(ctx, e.Client(), created.ID, created.PathWithNamespace)
		})
	})
}

// TestProjectForkRelation_CreateAndDelete_ReadsBack makes one project of
// each surface's own a fork of another, reads the upstream off the answer
// and off GitLab itself, and removes the relation.
//
// Replaces: TestMeta_ProjectForkRelations
func TestProjectForkRelation_CreateAndDelete_ReadsBack(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		source := fixture.NewProject(e, fixture.WithNamePrefix("relsource"))
		fork := fixture.NewProject(e, fixture.WithNamePrefix("reldown"))
		params := map[string]any{"project_id": fork.IDParam()}

		related := harness.Do[projects.Output](s, actionProjectCreateForkRelation, withParams(params, map[string]any{"forked_from_id": source.ID}))
		if related.ID != fork.ID || related.ForkedFromProject == nil || related.ForkedFromProject.ID != source.ID {
			e.T.Errorf("create_fork_relation answered %+v, want project %d forked from %d", related, fork.ID, source.ID)
		}
		// The relation is also read back from GitLab, so the assertion is
		// about what it stored rather than about what the action echoed.
		if stored := readProject(e, fork); stored.ForkedFromProject == nil || stored.ForkedFromProject.ID != source.ID {
			e.T.Errorf("GitLab holds %+v as the upstream of project %d, want project %d", stored.ForkedFromProject, fork.ID, source.ID)
		}

		removed := harness.Do[toolutil.VoidOutput](s, actionProjectDeleteForkRelation, params)
		if removed.Status != voidStatusSuccess {
			e.T.Errorf("delete_fork_relation answered %+v, want a %s status", removed, voidStatusSuccess)
		}
		if stored := readProject(e, fork); stored.ForkedFromProject != nil {
			e.T.Errorf("GitLab still holds %+v as the upstream of project %d after the relation was deleted", stored.ForkedFromProject, fork.ID)
		}
	})
}

// readProject reads a project through client-go, for an assertion about
// what GitLab stored rather than what an action answered.
func readProject(e *harness.Env, project fixture.Project) *gl.Project {
	e.T.Helper()
	stored, _, err := e.Client().GL().Projects.GetProject(project.ID, nil, gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("reading project %d through client-go: %v", project.ID, err)
	}
	return stored
}
