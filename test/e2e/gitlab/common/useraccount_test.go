// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// useraccount_test.go covers what the run user's own account answers about
// itself: the alias of the current-user read, the listing filtered to the
// account and the read by ID, the counts and the event feed an account
// carries, the avatar lookup, the status it sets and reads back, the avatar
// it uploads and the token it mints for itself. Every session of the run
// shares this account, so the writes hold the current-user lock and put back
// what they changed.

package common

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/avatar"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The values the account writes carry.
const (
	// statusEmoji is the emoji the status scenario sets, one GitLab ships.
	statusEmoji = "coffee"
	// defaultStatusEmoji is UserStatus::DEFAULT_EMOJI, the emoji GitLab sets
	// for a status whose params carry none.
	defaultStatusEmoji = "speech_balloon"
	// avatarFilename names the PNG the avatar upload sends.
	avatarFilename = "e2e-avatar.png"
	// avatarLookupEmail is an address the avatar lookup hashes; it belongs to
	// nobody, which is the case that exercises the gravatar fallback.
	avatarLookupEmail = "e2e-avatar-lookup@e2e-test.invalid"
	// avatarLookupSize is the pixel size the avatar lookup asks for. It is
	// passed rather than left out because the individual surface derives its
	// required list from the input struct's json tags, where a field without
	// omitempty is required, so the size the handler treats as optional is a
	// required property of gitlab_get_avatar and the call is refused without
	// it. The other two surfaces take the required list from the jsonschema
	// tags instead, where only the email is marked, and accept the same call
	// with no size at all.
	avatarLookupSize = 64
	// selfTokenScope is the one scope GitLab lets an account mint a token
	// with for itself.
	selfTokenScope = "k8s_proxy"
	// selfTokenLifetime is how long that token lives.
	selfTokenLifetime = 30 * 24 * time.Hour
)

// TestUserMe_Alias_NamesTheRunUser reads the authenticated user through the
// alias the user tool keeps for it and checks it is the run's user. The
// individual surface is left out because the alias declares the tool name
// user.current already registered, so there it is user.current that answers.
//
// Replaces: TestMeta_UserSelf
func TestUserMe_Alias_NamesTheRunUser(t *testing.T) {
	e := harness.New(t)
	rt := e.Runtime()

	harness.OnSurfaces(e, "user.me declares the individual tool name user.current owns, so the individual surface reaches the account through user.current",
		[]harness.Surface{harness.SurfaceDynamic, harness.SurfaceMeta}, func(e *harness.Env, surface harness.Surface) {
			s := e.On(surface)
			me := harness.Do[users.Output](s, actionUserMe, nil)
			if me.ID != rt.UserID || me.Username != rt.Username {
				e.T.Errorf("user me answered %d %q, want the run's user %d %q", me.ID, me.Username, rt.UserID, rt.Username)
			}
		})
}

// TestUserAccount_ListAndGet_FindTheRunUser lists users filtered to the run
// user's name and reads the account by ID, on every surface, checking both
// answer with the run's own user, and that the read carries what GitLab sends
// an administrator alone.
//
// Replaces: TestIndividual_Users, TestMeta_Users
func TestUserAccount_ListAndGet_FindTheRunUser(t *testing.T) {
	e := harness.New(t)
	rt := e.Runtime()

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		filters := map[string]any{"username": rt.Username}
		if rt.Build == edition.BuildEnterprise {
			// Community Edition has no such filter, and the server refuses it there.
			filters["skip_ldap"] = true
		}
		listed := harness.Do[users.ListOutput](s, actionUserList, filters)
		if len(listed.Users) != 1 || listed.Users[0].ID != rt.UserID {
			e.T.Errorf("user list filtered to %q answered %d user(s) %+v, want exactly the run's user %d", rt.Username, len(listed.Users), listed.Users, rt.UserID)
		}

		got := harness.Do[users.Output](s, actionUserGet, map[string]any{"user_id": rt.UserID})
		if got.ID != rt.UserID || got.Username != rt.Username {
			e.T.Errorf("user get answered %d %q, want %d %q", got.ID, got.Username, rt.UserID, rt.Username)
		}
		// GitLab sends the role and the sign-in count to an administrator alone,
		// and the trial flag of the namespace only where it is an Enterprise
		// Edition, whatever its license.
		if sent := got.HighestRole != nil && got.SignInCount != nil; sent != rt.Admin {
			e.T.Errorf("user get answered highest_role %v and sign_in_count %v to a run user whose administrator flag is %t", got.HighestRole, got.SignInCount, rt.Admin)
		}
		if sent, want := got.Trial != nil, rt.Admin && rt.Enterprise; sent != want {
			e.T.Errorf("user get answered trial %v, want it present: %t (administrator %t, build %s)", got.Trial, want, rt.Admin, rt.Build)
		}
	})
}

// TestUserAccount_CountsFeedAndAvatar_AnswerForTheRunUser reads the
// association counts and the contribution events of the run user, which the
// shared World gives an issue, a merge request and a push to count, the events
// both by user ID and by username, and resolves an avatar for an address
// nobody owns.
//
// Replaces: TestMeta_UserSelf
func TestUserAccount_CountsFeedAndAvatar_AnswerForTheRunUser(t *testing.T) {
	e := harness.New(t)
	rt := e.Runtime()
	fixture.SharedWorld(e)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		counts := harness.Do[users.AssociationsCountOutput](s, actionUserAssociationsCount, map[string]any{"user_id": rt.UserID})
		if counts.IssuesCount < 1 || counts.MergeRequestsCount < 1 {
			e.T.Errorf("associations_count answered %+v, want at least the World's issue and merge request the run user authored", counts)
		}

		events := harness.Do[users.ContributionEventsOutput](s, actionUserContributionEvents, map[string]any{"user_id": rt.UserID})
		if len(events.Events) == 0 {
			e.T.Error("contribution_events answered no event for the run user, and the World was built by it")
		}
		for _, event := range events.Events {
			if event.ActionName == "" {
				e.T.Errorf("contribution event %d carries no action name: %+v", event.ID, event)
			}
		}

		byName := harness.Do[users.ContributionEventsOutput](s, actionUserContributionEvents, map[string]any{"user_id": rt.Username})
		if len(byName.Events) == 0 {
			e.T.Errorf("contribution_events by username %q answered no event for the run user, and the World was built by it", rt.Username)
		}

		found := harness.Do[avatar.GetOutput](s, actionUserAvatarGet, map[string]any{"email": avatarLookupEmail, "size": avatarLookupSize})
		if found.AvatarURL == "" {
			e.T.Errorf("avatar_get answered no URL for %s", avatarLookupEmail)
		}
	})
}

// membershipPageLimit bounds the pages findNamespaceMembership reads, at 100
// memberships a page. Every scenario that makes a group makes the run user
// its owner, so by the time this file runs in a complete run the run user's
// groups fill more than one page; a twentieth page would mean two thousand
// groups, which no run makes, so reaching it means the listing is going round
// rather than on.
const membershipPageLimit = 20

// findNamespaceMembership reads the user's group memberships page by page,
// following each page's next_page, and returns the one on the group with the
// given ID, or nil when the last page has gone by without it, together with
// how many memberships it read. It fails the test when a page says more
// follow without naming a later page, or when the listing has not ended
// within [membershipPageLimit] pages.
func findNamespaceMembership(e *harness.Env, s *harness.Session, userID, groupID int64) (*users.UserMembershipOutput, int) {
	e.T.Helper()
	read := 0
	page := int64(1)
	for range membershipPageLimit {
		got := harness.Do[users.UserMembershipsOutput](s, actionUserMemberships, map[string]any{"user_id": userID, "type": "Namespace", "per_page": 100, "page": page})
		read += len(got.Memberships)
		for _, membership := range got.Memberships {
			if membership.SourceID == groupID && membership.SourceType == "Namespace" {
				return &membership, read
			}
		}
		if !got.Pagination.HasMore {
			return nil, read
		}
		if got.Pagination.NextPage <= page {
			e.T.Fatalf("page %d of the memberships of user %d says more follow and names next page %d", page, userID, got.Pagination.NextPage)
		}
		page = got.Pagination.NextPage
	}
	e.T.Fatalf("the memberships of user %d were still naming a next page after %d pages (%d memberships read)", userID, membershipPageLimit, read)
	return nil, read
}

// TestUserAccount_AdminReads_MembershipsAndActivities reads the run user's
// memberships, which the shared World's group is one of, and the instance's
// user activity feed, which the run user is in after building the World.
// Both endpoints answer administrators only. The World's group is looked
// for on every page of the memberships: the run user owns every group the
// run has made, and in a complete run those are more than one page holds.
//
// Replaces: TestMeta_UserSelf
func TestUserAccount_AdminReads_MembershipsAndActivities(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	rt := e.Runtime()
	world := fixture.SharedWorld(e)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		membership, read := findNamespaceMembership(e, s, rt.UserID, world.Group.ID)
		switch {
		case membership == nil:
			e.T.Errorf("none of the %d group memberships of user %d names the World's group %d", read, rt.UserID, world.Group.ID)
		case membership.AccessLevel != int64(gl.OwnerPermissions):
			e.T.Errorf("the run user holds access level %d on the World's group %d, want owner (%d)", membership.AccessLevel, world.Group.ID, gl.OwnerPermissions)
		}

		activities := harness.Do[users.UserActivitiesOutput](s, actionUserActivities, map[string]any{"per_page": 100})
		if !slices.ContainsFunc(activities.Activities, func(activity users.UserActivityOutput) bool { return activity.Username == rt.Username }) {
			e.T.Errorf("the activity feed does not name the run user %q, who pushed the World's commit: %+v", rt.Username, activities.Activities)
		}
	})
}

// TestUserStatus_SetAndReadBack_RoundTrips sets the run user's status on
// every surface and reads it back three times, as the current user's status,
// by user ID and by username, holding the current-user lock and restoring the
// status that was there before.
//
// Replaces: TestMeta_UserSelf
func TestUserStatus_SetAndReadBack_RoundTrips(t *testing.T) {
	e := harness.New(t, harness.Locks(harness.LockCurrentUserState))
	rt := e.Runtime()
	restoreUserStatus(e)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		message := "e2e " + string(surface) + " " + e.RunID()

		set := harness.Do[users.StatusOutput](s, actionUserSetStatus, map[string]any{"emoji": statusEmoji, "message": message})
		if set.Emoji != statusEmoji || set.Message != message {
			e.T.Errorf("set_status answered emoji %q message %q, want %q %q", set.Emoji, set.Message, statusEmoji, message)
		}

		current := harness.Do[users.StatusOutput](s, actionUserCurrentStatus, nil)
		if current.Emoji != statusEmoji || current.Message != message {
			e.T.Errorf("current_user_status answered emoji %q message %q right after the set, want %q %q", current.Emoji, current.Message, statusEmoji, message)
		}

		got := harness.Do[users.StatusOutput](s, actionUserGetStatus, map[string]any{"user_id": rt.UserID})
		if got.Emoji != statusEmoji || got.Message != message {
			e.T.Errorf("get_status of user %d answered emoji %q message %q, want %q %q", rt.UserID, got.Emoji, got.Message, statusEmoji, message)
		}

		byName := harness.Do[users.StatusOutput](s, actionUserGetStatus, map[string]any{"user_id": rt.Username})
		if byName.Emoji != statusEmoji || byName.Message != message {
			e.T.Errorf("get_status of user %q answered emoji %q message %q, want %q %q", rt.Username, byName.Emoji, byName.Message, statusEmoji, message)
		}
	})
}

// restoreUserStatus reads the run user's status through client-go and
// registers putting it back, so a test that changes it leaves the account
// as it found it. A status that was empty is cleared, which is what setting
// an empty emoji and message does.
func restoreUserStatus(e *harness.Env) {
	e.T.Helper()

	before, _, err := e.Client().GL().Users.CurrentUserStatus(gl.WithContext(e.Ctx))
	if err != nil {
		e.T.Fatalf("reading the run user's status before changing it: %v", err)
	}
	e.Defer("the run user's status", func(ctx context.Context) error {
		_, _, restoreErr := e.Client().GL().Users.SetUserStatus(&gl.UserStatusOptions{
			Emoji:   new(before.Emoji),
			Message: new(before.Message),
		}, gl.WithContext(ctx))
		return restoreErr
	})
}

// TestUserAvatar_Upload_SetsTheRunUsersAvatar uploads a one-pixel PNG as the
// run user's avatar on every surface and checks the profile comes back with
// an avatar URL. GitLab keeps one avatar per account and offers no way to
// remove it, so the upload replaces whatever was there and stays.
//
// Replaces: TestIndividual_UserAvatarUpload
func TestUserAvatar_Upload_SetsTheRunUsersAvatar(t *testing.T) {
	e := harness.New(t, harness.Locks(harness.LockCurrentUserState))
	png := fixture.PNGBase64(e)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		uploaded := harness.Do[users.Output](s, actionUserUploadAvatar, map[string]any{"filename": avatarFilename, "content_base64": png})
		if uploaded.AvatarURL == "" {
			e.T.Errorf("upload_avatar answered %+v, want a profile carrying the new avatar's URL", uploaded)
		}
	})
}

// TestUserPAT_CurrentUser_MintsAK8sProxyToken mints a token for the run
// user on every surface, with the one scope GitLab lets an account grant
// itself, checks the answer carries the secret and names the account, and
// revokes it afterwards through client-go.
//
// Replaces: TestMeta_UserServiceAccounts
func TestUserPAT_CurrentUser_MintsAK8sProxyToken(t *testing.T) {
	e := harness.New(t)
	rt := e.Runtime()

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("selfpat")

		minted := harness.Do[users.CurrentUserPATOutput](s, actionUserCreateCurrentUserPAT, map[string]any{
			"name": name, "scopes": []string{selfTokenScope}, "expires_at": time.Now().Add(selfTokenLifetime).Format(time.DateOnly),
		})
		if minted.ID == 0 || minted.Token == "" {
			e.T.Fatalf("create_current_user_pat answered %+v, want a token with an ID and its secret", minted)
		}
		e.Defer("token "+name, func(ctx context.Context) error { return revokePersonalToken(ctx, e, minted.ID) })
		if minted.Name != name || minted.UserID != rt.UserID || !slices.Contains(minted.Scopes, selfTokenScope) {
			e.T.Errorf("create_current_user_pat answered name %q user %d scopes %v, want %q %d [%s]", minted.Name, minted.UserID, minted.Scopes, name, rt.UserID, selfTokenScope)
		}
	})
}

// TestUserPAT_CurrentUser_MintsAFineGrainedToken mints a fine-grained token
// for the run user on every surface, with a grant at the user boundary and
// no classic scopes, which this route limits to k8s_proxy and self_rotate,
// checks the answer is granular and carries the grant as it was sent, and
// revokes it afterwards. The grant could not be sent before client-go
// modeled it (issue 1115).
func TestUserPAT_CurrentUser_MintsAFineGrainedToken(t *testing.T) {
	e := harness.New(t)
	rt := e.Runtime()

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		name := e.Name("selffg")

		minted := harness.Do[users.CurrentUserPATOutput](s, actionUserCreateCurrentUserPAT, map[string]any{
			"name":            name,
			"granular_scopes": []map[string]any{{"access": fixture.AccessUser, "permissions": []string{"read_user"}}},
			"expires_at":      time.Now().Add(selfTokenLifetime).Format(time.DateOnly),
		})
		if minted.ID == 0 || minted.Token == "" {
			e.T.Fatalf("create_current_user_pat answered %+v, want a token with an ID and its secret", minted)
		}
		e.Defer("token "+name, func(ctx context.Context) error { return revokePersonalToken(ctx, e, minted.ID) })
		want := []toolutil.TokenGranularScopeOutput{{Access: fixture.AccessUser, Permissions: []string{"read_user"}}}
		if minted.UserID != rt.UserID || !minted.Granular || !reflect.DeepEqual(minted.GranularScopes, want) {
			e.T.Errorf("create_current_user_pat answered user %d granular %t granular_scopes %+v, want %d true %+v",
				minted.UserID, minted.Granular, minted.GranularScopes, rt.UserID, want)
		}
	})
}

// revokePersonalToken revokes a personal access token by ID through
// client-go, tolerating one already gone or already revoked, which is the
// state a test that revoked or rotated it leaves behind.
func revokePersonalToken(ctx context.Context, e *harness.Env, tokenID int64) error {
	_, err := e.Client().GL().PersonalAccessTokens.RevokePersonalAccessTokenByID(tokenID, gl.WithContext(ctx))
	if err != nil && !fixture.IsStatus(err, http.StatusNotFound) && !fixture.IsStatus(err, http.StatusBadRequest) {
		return err
	}
	return nil
}
