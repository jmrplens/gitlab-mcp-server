// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// userpreferences_test.go covers the run user's own account settings that no
// client-go method reaches: its preferences, read and changed and put back;
// the PATCH of its status, which changes the field it sends and keeps the
// rest; its counts; and its Support PIN, which it creates and reads and an
// administrator reads by user ID and revokes. Every scenario holds the
// current-user lock, since every session shares the run user's account.

package common

import (
	"context"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestUserPreferences_ReadFlipAndRestore reads the run user's preferences on
// every surface, flips view_diffs_file_by_file, checks the answer and a fresh
// read carry the new value, and flips it back.
func TestUserPreferences_ReadFlipAndRestore(t *testing.T) {
	e := harness.New(t, harness.Locks(harness.LockCurrentUserState))
	rt := e.Runtime()

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		before := harness.Do[users.PreferencesOutput](s, actionUserPreferencesGet, nil)
		if before.UserID != rt.UserID {
			e.T.Fatalf("preferences_get answered the preferences of user %d, want the run user %d", before.UserID, rt.UserID)
		}

		// The preference goes back when the test ends even if a step below
		// ends it first. Putting it back is idempotent, so the restore the
		// scenario asserts on below leaves this one nothing to change.
		original := map[string]any{"view_diffs_file_by_file": before.ViewDiffsFileByFile}
		e.Defer("the run user's view_diffs_file_by_file preference", func(ctx context.Context) error {
			_, err := harness.Undo[users.PreferencesOutput](ctx, s, actionUserPreferencesUpdate, original)
			return err
		})

		flipped := harness.Do[users.PreferencesOutput](s, actionUserPreferencesUpdate, map[string]any{"view_diffs_file_by_file": !before.ViewDiffsFileByFile})
		if flipped.ViewDiffsFileByFile == before.ViewDiffsFileByFile {
			e.T.Errorf("preferences_update answered view_diffs_file_by_file %t, want it flipped", flipped.ViewDiffsFileByFile)
		}
		reread := harness.Do[users.PreferencesOutput](s, actionUserPreferencesGet, nil)
		if reread.ViewDiffsFileByFile != flipped.ViewDiffsFileByFile {
			e.T.Errorf("a fresh read answered view_diffs_file_by_file %t, want %t", reread.ViewDiffsFileByFile, flipped.ViewDiffsFileByFile)
		}

		restored := harness.Do[users.PreferencesOutput](s, actionUserPreferencesUpdate, original)
		if restored.ViewDiffsFileByFile != before.ViewDiffsFileByFile {
			e.T.Errorf("putting view_diffs_file_by_file back answered %t, want %t", restored.ViewDiffsFileByFile, before.ViewDiffsFileByFile)
		}
	})
}

// TestUserStatus_Patch_KeepsTheMessageItDoesNotSend sets the run user's
// status on every surface, patches only its availability, and checks the
// message the PATCH did not send is kept, restoring the status after. The
// emoji is not kept: Users::SetStatusService sets speech_balloon for params
// that carry none, as the route's own parameter documentation says, which
// the update_status schema tells the caller.
func TestUserStatus_Patch_KeepsTheMessageItDoesNotSend(t *testing.T) {
	e := harness.New(t, harness.Locks(harness.LockCurrentUserState))
	restoreUserStatus(e)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		message := "e2e patch " + string(surface) + " " + e.RunID()
		harness.DoVoid(s, actionUserSetStatus, map[string]any{"emoji": statusEmoji, "message": message, "availability": "not_set"})

		patched := harness.Do[users.StatusOutput](s, actionUserUpdateStatus, map[string]any{"availability": "busy"})
		if patched.Availability != "busy" {
			e.T.Errorf("update_status answered availability %q, want busy", patched.Availability)
		}
		if patched.Message != message {
			e.T.Errorf("update_status answered message %q, want the %q it did not send kept", patched.Message, message)
		}
		if patched.Emoji != defaultStatusEmoji {
			e.T.Errorf("update_status answered emoji %q, want the %q GitLab sets when the PATCH leaves the emoji out", patched.Emoji, defaultStatusEmoji)
		}
		current := harness.Do[users.StatusOutput](s, actionUserCurrentStatus, nil)
		if current.Availability != "busy" || current.Message != message {
			e.T.Errorf("current_user_status answered %+v after the patch, want busy with the message kept", current)
		}
	})
}

// TestUserCounts_ReadsTheRunUsersCounts reads the run user's counts on every
// surface and checks each is a count.
func TestUserCounts_ReadsTheRunUsersCounts(t *testing.T) {
	e := harness.New(t)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		counts := harness.Do[users.CountsOutput](e.On(surface), actionUserCounts, nil)
		if counts.MergeRequests < 0 || counts.AssignedIssues < 0 || counts.AssignedMergeRequests < 0 ||
			counts.ReviewRequestedMergeRequests < 0 || counts.Todos < 0 {
			e.T.Errorf("counts answered %+v, want counts", counts)
		}
		if counts.AssignedMergeRequests < counts.MergeRequests {
			e.T.Errorf("counts answered %d assigned merge requests and %d open ones, want every open one among the assigned", counts.AssignedMergeRequests, counts.MergeRequests)
		}
	})
}

// TestUserSupportPin_CreateReadAndRevoke creates a Support PIN for the run
// user on every surface, reads it as the user and, as an administrator, by
// the user's ID, revokes it by the user's ID, and checks the user's read is
// then refused.
func TestUserSupportPin_CreateReadAndRevoke(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockCurrentUserState))
	rt := e.Runtime()

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		created := harness.Do[users.SupportPinOutput](s, actionUserSupportPinCreate, nil)
		if created.Pin == "" || created.ExpiresAt == "" {
			e.T.Fatalf("support_pin_create answered %+v, want a PIN with its expiry", created)
		}

		own := harness.Do[users.SupportPinOutput](s, actionUserSupportPinGet, nil)
		if own.Pin != created.Pin {
			e.T.Errorf("support_pin_get answered PIN %q, want the %q just created", own.Pin, created.Pin)
		}
		theirs := harness.Do[users.SupportPinOutput](s, actionUserSupportPinGetForUser, map[string]any{"user_id": rt.UserID})
		if theirs.Pin != created.Pin || theirs.UserID != rt.UserID {
			e.T.Errorf("support_pin_get_for_user answered %+v, want PIN %q of user %d", theirs, created.Pin, rt.UserID)
		}

		revoked := harness.Do[users.SupportPinRevokeOutput](s, actionUserSupportPinRevokeForUsr, map[string]any{"user_id": rt.UserID})
		if !revoked.Revoked || revoked.UserID != rt.UserID {
			e.T.Errorf("support_pin_revoke_for_user answered %+v, want user %d's PIN revoked", revoked, rt.UserID)
		}
		harness.ExpectToolError(s, actionUserSupportPinGet, nil, "user.support_pin_create")
	})
}
