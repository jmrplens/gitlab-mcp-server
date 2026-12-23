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

// confirmHardDelete asks before a user is deleted with hard_delete, and
// returns nil when the deletion may proceed. hardDelete is the call's flag:
// without it GitLab moves the user's contributions to the ghost user and
// refuses the sole owner of a group, and the confirmation every destructive
// action raises before its handler runs is the only one.
//
// With the flag GitLab deletes those contributions, other people's threads
// among them, and every group the user alone owns with its projects, which
// the general question, naming the action alone, does not say. A person who
// approved deleting an account has not approved that, so they are asked again
// in words that name it. A call that carries confirm=true answers both, which
// is why the action's description says the same. The arguments alone decide,
// so nothing is read.
func confirmHardDelete(ctx context.Context, userID int64, hardDelete *bool) error {
	if hardDelete == nil || !*hardDelete {
		return nil
	}
	question := i18n.New(i18n.ConfirmUserHardDelete, i18n.S("id", strconv.FormatInt(userID, 10)))
	return toolutil.ConfirmGuardedCall(ctx, "delete_user", toolutil.UserHardDeleteConfirmID, question,
		"the user declined deleting the account's contributions and groups; delete it without hard_delete to keep the contributions under GitLab's ghost user, or leave the account as it is")
}
