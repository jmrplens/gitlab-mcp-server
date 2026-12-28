// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupmembers

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/members"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// WriteOutput is the answer to adding or editing a group member: the member
// GitLab answered with, its fields at the top level, or none of them when
// GitLab answered without it. What it answers then is
// [members.WriteAnswer], since the project and the group routes are one
// implementation in lib/api/members.rb.
type WriteOutput struct {
	toolutil.HintableOutput
	members.WriteAnswer
	*Output
}

// writeOutput publishes the answer to a member write.
func writeOutput(operation string, m *gl.GroupMember, resp *gl.Response, captured *gitlabclient.ResponseCapture) (WriteOutput, error) {
	if m == nil || m.ID == 0 {
		answer, err := members.ReadWriteAnswer(operation, actionGroupMembers, resp, captured)
		return WriteOutput{WriteAnswer: answer}, err
	}
	extra, err := toolutil.CapturedMember(captured)
	if err != nil {
		return WriteOutput{}, toolutil.WrapErr(operation, err)
	}
	out := convertMember(m, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return WriteOutput{Status: members.WriteStatusSuccess, Output: &out}, nil
}

// FormatMemberWriteMarkdown renders the answer to adding or editing a group
// member: the member's card, or what GitLab said without it.
func FormatMemberWriteMarkdown(v WriteOutput) string {
	if v.Output == nil {
		return members.FormatWriteAnswerMarkdown(v.WriteAnswer, toolutil.HintAction(actionGroupMembers, "see who is a member now"))
	}
	return FormatMemberMarkdown(*v.Output)
}
