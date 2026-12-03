// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// userfollows_test.go covers following: the run user follows a fixture user,
// following again changes nothing, the fixture user's followers and the run
// user's followed accounts each list the other, and the unfollow takes the
// run user off the list. The fixture user is the only account either list
// names that the scenario created, so nothing another scenario does moves it.

package common

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/users"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestUserFollows_FollowListAndUnfollow follows a fixture user on every
// surface, reads both follow lists, and unfollows.
func TestUserFollows_FollowListAndUnfollow(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))
	rt := e.Runtime()

	harness.SurfacesWith(e, func(e *harness.Env) fixture.User {
		return fixture.NewUser(e, "followee")
	}, func(e *harness.Env, surface harness.Surface, user fixture.User) {
		s := e.On(surface)
		target := map[string]any{"user_id": user.ID}

		followed := harness.Do[users.FollowOutput](s, actionUserFollow, target)
		if !followed.Following || !followed.Changed || followed.User.ID != user.ID {
			e.T.Errorf("follow answered %+v, want user %d followed", followed, user.ID)
		}
		again := harness.Do[users.FollowOutput](s, actionUserFollow, target)
		if again.Changed {
			e.T.Errorf("following user %d again answered %+v, want no change", user.ID, again)
		}

		followers := harness.Do[users.FollowListOutput](s, actionUserFollowers, target)
		if !containsID(followUserIDs(followers.Users), rt.UserID) {
			e.T.Errorf("the followers of user %d do not hold the run user %d: %+v", user.ID, rt.UserID, followers.Users)
		}
		following := harness.Do[users.FollowListOutput](s, actionUserFollowing, map[string]any{"user_id": rt.UserID, "per_page": 100})
		if !containsID(followUserIDs(following.Users), user.ID) {
			e.T.Errorf("the accounts the run user follows do not hold user %d: %+v", user.ID, following.Users)
		}

		unfollowed := harness.Do[users.FollowOutput](s, actionUserUnfollow, target)
		if unfollowed.Following || !unfollowed.Changed {
			e.T.Errorf("unfollow answered %+v, want user %d unfollowed", unfollowed, user.ID)
		}
		after := harness.Do[users.FollowListOutput](s, actionUserFollowers, target)
		if containsID(followUserIDs(after.Users), rt.UserID) {
			e.T.Errorf("the followers of user %d still hold the run user after the unfollow", user.ID)
		}
	})
}

// followUserIDs collects the IDs of the users a follow list holds.
func followUserIDs(listed []users.FollowUserOutput) []int64 {
	ids := make([]int64, 0, len(listed))
	for _, u := range listed {
		ids = append(ids, u.ID)
	}
	return ids
}
