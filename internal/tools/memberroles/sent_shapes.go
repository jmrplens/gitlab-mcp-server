// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package memberroles

import (
	"fmt"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// roleExtra is what ee/lib/api/entities/member_role.rb sends on a member role
// that client-go's MemberRole does not carry, or carries as a bool that cannot
// tell a permission the instance never sent from a denied one, read from the
// captured response beside the SDK's own decode (ADR-0021). It is
// [toolutil.MemberRoleExtra], which says why the names come from the live
// record and why each is a pointer, so that a role these routes answer with
// and the role a membership nests are held to one list of permissions.
//
// These stay off [Permissions], which is a fragment of the create inputs as
// well as part of the output: it holds the 20 permissions [Output] reads from
// client-go's MemberRole, and [Output] publishes the rest from here. The ones
// a create accepts are on [CustomAbilities], which client-go's create options
// carry, and on [UnmodeledPermissions], which they do not, and only the inputs
// embed those two.
type roleExtra = toolutil.MemberRoleExtra

// capturedRole reads the permissions of [roleExtra] off the answer to a request
// that returned one role.
func capturedRole(capture *gitlabclient.ResponseCapture) (roleExtra, error) {
	var extra roleExtra
	if err := capture.Decode(&extra); err != nil {
		return roleExtra{}, err
	}
	return extra, nil
}

// capturedRoles reads the same off a list answer, one extra per role in the
// list's order.
//
// The count is held to what the SDK decoded: the two read the same bytes, so a
// difference is a fault in this reader rather than in the answer.
func capturedRoles(capture *gitlabclient.ResponseCapture, decoded int) ([]roleExtra, error) {
	var extras []roleExtra
	if err := capture.Decode(&extras); err != nil {
		return nil, err
	}
	if len(extras) != decoded {
		return nil, fmt.Errorf("the captured answer holds %d member roles and the SDK decoded %d", len(extras), decoded)
	}
	return extras, nil
}
