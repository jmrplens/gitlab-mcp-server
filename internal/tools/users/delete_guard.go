// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// delete_guard.go guards the deletion of a user that takes the user's
// contributions and groups with it.

package users

import (
	"context"
	"strconv"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/i18n"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// hardDeleteEffect is what a deletion destroys beyond the account, and false
// for one without hard_delete: GitLab then moves the user's contributions to
// the ghost user and refuses the sole owner of a group.
//
// With the flag GitLab deletes those contributions, other people's threads
// among them, and every group the user alone owns with its projects, which
// the general confirmation, naming the action alone, does not say. It has two
// readers: [confirmHardDelete] asks it of a person, and the route carries it
// ([toolutil.ActionRoute.WithDestructiveEffect]) into the refusal of a call
// nobody can be asked about.
func hardDeleteEffect(input DeleteInput) (question i18n.Message, asks bool) {
	if input.HardDelete == nil || !*input.HardDelete {
		return question, false
	}
	return i18n.New(i18n.ConfirmUserHardDelete, i18n.S("id", strconv.FormatInt(input.UserID, 10))), true
}

// confirmHardDelete asks before a user is deleted with hard_delete, and
// returns nil when the deletion may proceed. A deletion without the flag is
// confirmed once, before its handler runs, as every destructive action is.
//
// A person who approved deleting an account has not approved losing what
// [hardDeleteEffect] names, so they are asked again in words that name it. A
// call that carries confirm=true answers both, which is why the action's
// description and the refusal that asks for confirm=true name it too. The
// arguments alone decide, so nothing is read.
func confirmHardDelete(ctx context.Context, input DeleteInput) error {
	question, asks := hardDeleteEffect(input)
	if !asks {
		return nil
	}
	return toolutil.ConfirmGuardedCall(ctx, "delete_user", toolutil.UserHardDeleteConfirmID, question,
		"the user declined deleting the account's contributions and groups; delete it without hard_delete to keep the contributions under GitLab's ghost user, or leave the account as it is")
}
