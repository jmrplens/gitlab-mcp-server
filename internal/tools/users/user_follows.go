// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package users

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The follow routes of lib/api/users.rb, none of which client-go has a method
// for. Following and unfollowing answer the user followed as
// API::Entities::UserBasic, or 304 Not Modified when there was nothing to
// change, and the two lists page through API::Entities::UserBasic.
const (
	followPathFormat    = "users/%d/follow"
	unfollowPathFormat  = "users/%d/unfollow"
	followersPathFormat = "users/%d/followers"
	followingPathFormat = "users/%d/following"
	opFollow            = "user_follow"
	opUnfollow          = "user_unfollow"
	opFollowers         = "user_followers"
	opFollowing         = "user_following"
	followNotFoundHint  = "verify user_id with user.get or user.list; a user whose profile is private is answered as not found"
)

// FollowInput names the user to follow or unfollow.
type FollowInput struct {
	UserID int64 `json:"user_id" jsonschema:"ID of the user to follow or unfollow,required"`
}

// FollowListInput names the user whose followers, or whose followed
// accounts, are listed, and the page.
type FollowListInput struct {
	UserID int64 `json:"user_id" jsonschema:"ID of the user,required"`
	toolutil.PaginationInput
}

// FollowUserOutput is a user as API::Entities::UserBasic sends one in the
// follow routes.
type FollowUserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Name        string `json:"name"`
	PublicEmail string `json:"public_email,omitempty"`
	State       string `json:"state"`
	Locked      bool   `json:"locked"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	AvatarPath  string `json:"avatar_path,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// FollowOutput is the result of a follow or an unfollow: the user named and
// whether the call changed anything. GitLab answers 304 Not Modified, with
// no body, to a follow of a user already followed and to an unfollow of one
// not followed, so Changed is false and User carries only the ID.
type FollowOutput struct {
	toolutil.HintableOutput
	Following bool             `json:"following"`
	Changed   bool             `json:"changed"`
	User      FollowUserOutput `json:"user"`
}

// FollowListOutput is one page of a user's followers or followed accounts.
type FollowListOutput struct {
	toolutil.HintableOutput
	UserID     int64                     `json:"user_id"`
	Relation   string                    `json:"relation"`
	Users      []FollowUserOutput        `json:"users"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// The two relations a follow list reads.
const (
	relationFollowers = "followers"
	relationFollowing = "following"
)

// Follow follows a user (POST /users/:id/follow).
func Follow(ctx context.Context, client *gitlabclient.Client, input FollowInput) (FollowOutput, error) {
	return sendFollow(ctx, client, opFollow, followPathFormat, input, true)
}

// Unfollow unfollows a user (POST /users/:id/unfollow).
func Unfollow(ctx context.Context, client *gitlabclient.Client, input FollowInput) (FollowOutput, error) {
	return sendFollow(ctx, client, opUnfollow, unfollowPathFormat, input, false)
}

// sendFollow posts a follow or an unfollow and reads the answer, telling a
// change from the 304 that says there was none.
func sendFollow(ctx context.Context, client *gitlabclient.Client, op, format string, input FollowInput, following bool) (FollowOutput, error) {
	if err := ctx.Err(); err != nil {
		return FollowOutput{}, err
	}
	if input.UserID <= 0 {
		return FollowOutput{}, toolutil.ErrRequiredInt64(op, "user_id")
	}
	var user FollowUserOutput
	resp, err := accountPost(ctx, client, fmt.Sprintf(format, input.UserID), nil, &user)
	if err != nil {
		return FollowOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, followNotFoundHint)
	}
	changed := resp == nil || resp.StatusCode != http.StatusNotModified
	if user.ID == 0 {
		user.ID = input.UserID
	}
	return FollowOutput{Following: following, Changed: changed, User: user}, nil
}

// Followers lists the accounts that follow a user (GET /users/:id/followers).
func Followers(ctx context.Context, client *gitlabclient.Client, input FollowListInput) (FollowListOutput, error) {
	return listFollows(ctx, client, opFollowers, followersPathFormat, relationFollowers, input)
}

// Following lists the accounts a user follows (GET /users/:id/following).
func Following(ctx context.Context, client *gitlabclient.Client, input FollowListInput) (FollowListOutput, error) {
	return listFollows(ctx, client, opFollowing, followingPathFormat, relationFollowing, input)
}

// listFollows reads one page of a follow list.
func listFollows(ctx context.Context, client *gitlabclient.Client, op, format, relation string, input FollowListInput) (FollowListOutput, error) {
	if err := ctx.Err(); err != nil {
		return FollowListOutput{}, err
	}
	if input.UserID <= 0 {
		return FollowListOutput{}, toolutil.ErrRequiredInt64(op, "user_id")
	}
	var query gl.ListOptions
	toolutil.ApplyListOptions(&query, input.PaginationInput, toolutil.KeysetPaginationInput{})
	var users []FollowUserOutput
	resp, err := accountGet(ctx, client, fmt.Sprintf(format, input.UserID), &query, &users)
	if err != nil {
		return FollowListOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, followNotFoundHint)
	}
	if users == nil {
		users = []FollowUserOutput{}
	}
	return FollowListOutput{
		UserID: input.UserID, Relation: relation, Users: users,
		Pagination: toolutil.PaginationFromResponse(resp),
	}, nil
}

// FormatFollowMarkdownString renders a follow or an unfollow.
func FormatFollowMarkdownString(o FollowOutput) string {
	var b strings.Builder
	heading := "Unfollowed User"
	if o.Following {
		heading = "Followed User"
	}
	card := toolutil.NewCard(&b, heading)
	card.Int("User ID", o.User.ID)
	card.Field("Username", o.User.Username)
	card.Field("Name", o.User.Name)
	card.Bool("Changed", o.Changed)
	if !o.Changed {
		if o.Following {
			card.Note("You already followed this user, so nothing changed.")
		} else {
			card.Note("You did not follow this user, so nothing changed.")
		}
	}
	card.End(toolutil.HintAction(actionUserFollowing, "list the accounts a user follows"))
	return b.String()
}

// FormatFollowListMarkdownString renders a page of a follow list.
func FormatFollowListMarkdownString(o FollowListOutput) string {
	title := "Followers of user " + strconv.FormatInt(o.UserID, 10)
	if o.Relation == relationFollowing {
		title = "Accounts followed by user " + strconv.FormatInt(o.UserID, 10)
	}
	if len(o.Users) == 0 {
		return toolutil.EmptyMessage(strings.ToLower(title[:1]) + title[1:])
	}
	var b strings.Builder
	toolutil.WriteListHeading(&b, title, len(o.Users), o.Pagination)
	b.WriteString(toolutil.MarkdownTableHeader("ID", "Username", "Name", "State"))
	for _, u := range o.Users {
		b.WriteString(toolutil.MarkdownTableRow(
			strconv.FormatInt(u.ID, 10),
			toolutil.MdUserLink(u.Username, u.WebURL),
			toolutil.EscapeMdTableCell(u.Name),
			toolutil.EscapeMdTableCell(u.State),
		))
	}
	toolutil.WriteListFooter(&b, o.Pagination, true, hintGetUser)
	return b.String()
}
