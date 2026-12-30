// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package members

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two statuses a member write reports. A write GitLab refused is an error
// and carries none.
const (
	WriteStatusSuccess = "success"
	WriteStatusPending = "pending_approval"
)

// WriteAnswer is what GitLab says of an added or edited member beside the
// member itself, and all it says when it answers without one
// (lib/api/members.rb and the Enterprise half of
// lib/api/helpers/members_helpers.rb). The project and the group routes are
// one implementation there, so internal/tools/groupmembers publishes this type
// too.
type WriteAnswer struct {
	Status string `json:"status" jsonschema:"success when GitLab made the change. pending_approval when an administrator has to approve it first, and then nothing has changed yet for the users waiting. Any other user of the same call was added, except an unknown username, which GitLab skips"`
	// QueuedUsers needs an instance that has administrator approval for role
	// promotions turned on, which GitLab offers on Ultimate, Self-Managed and
	// Dedicated.
	QueuedUsers map[string]string `json:"queued_users,omitempty" tier:"ultimate" jsonschema:"Username of each user waiting for an administrator, with GitLab's message"`
}

// WriteOutput is the answer to adding or editing a project member: the member
// GitLab answered with, its fields at the top level, or none of them when
// GitLab answered without it.
type WriteOutput struct {
	toolutil.HintableOutput
	WriteAnswer
	*Output
}

// writeOutput publishes the answer to a member write.
func writeOutput(operation string, m *gl.ProjectMember, resp *gl.Response, captured *gitlabclient.ResponseCapture) (WriteOutput, error) {
	if m == nil || m.ID == 0 {
		answer, err := ReadWriteAnswer(operation, actionMembersList, resp, captured)
		return WriteOutput{WriteAnswer: answer}, err
	}
	extra, err := toolutil.CapturedMember(captured)
	if err != nil {
		return WriteOutput{}, toolutil.WrapErr(operation, err)
	}
	out := ToOutput(m, extra)
	toolutil.FillEmbeddedUsers(captured, &out)
	return WriteOutput{Status: WriteStatusSuccess, Output: &out}, nil
}

// ReadWriteAnswer reads the answer to a member write that holds no member,
// which client-go decodes into a member with every field at its zero.
//
// GitLab gives three. A change to one user that an administrator has to
// approve is a 202 whose message maps the username to the reason. A call
// adding several users is a 201 with a status, and the users waiting for an
// administrator beside it. The same 201 carries the status error, and one
// text for all of them, when GitLab refused any of the users: the others may
// have been added, so the error says to read listAction, which lists the
// members of the scope.
func ReadWriteAnswer(operation, listAction string, resp *gl.Response, captured *gitlabclient.ResponseCapture) (WriteAnswer, error) {
	unexplained := fmt.Errorf("%s: GitLab answered without the member and without saying what it did. Read %s to see whether the change was made before repeating it",
		operation, listAction)
	if resp.StatusCode == http.StatusAccepted {
		var queued struct {
			Message map[string]string `json:"message"`
		}
		if err := captured.Decode(&queued); err != nil {
			return WriteAnswer{}, toolutil.WrapErr(operation, err)
		}
		if len(queued.Message) == 0 {
			return WriteAnswer{}, unexplained
		}
		return WriteAnswer{Status: WriteStatusPending, QueuedUsers: queued.Message}, nil
	}

	var several severalUsersAnswer
	if err := captured.Decode(&several); err != nil {
		return WriteAnswer{}, toolutil.WrapErr(operation, err)
	}
	switch {
	case several.Status == "error":
		return WriteAnswer{}, refusedUsersError(operation, listAction, several)
	case several.Status != "success":
		return WriteAnswer{}, unexplained
	case len(several.QueuedUsers) > 0:
		return WriteAnswer{Status: WriteStatusPending, QueuedUsers: several.QueuedUsers}, nil
	}
	return WriteAnswer{Status: WriteStatusSuccess}, nil
}

// severalUsersAnswer is what GitLab answers a call that adds several users
// with. Reason is there only when it refused the whole call before it added
// anybody: too many users, too few seats or a locked membership
// (app/services/members/create_service.rb).
type severalUsersAnswer struct {
	Status      string            `json:"status"`
	Message     string            `json:"message"`
	Reason      string            `json:"reason"`
	QueuedUsers map[string]string `json:"queued_users"`
}

// refusedUsersError is the error for a call in which GitLab refused at least
// one user. It names the ones waiting for an administrator too, since their
// requests stand.
func refusedUsersError(operation, listAction string, answer severalUsersAnswer) error {
	message, queued := strings.TrimSuffix(toolutil.BoundedGitLabMessage(answer.Message), "."), answer.QueuedUsers
	if answer.Reason != "" {
		return fmt.Errorf("%s: GitLab refused the whole call and added nobody: %s", operation, message)
	}
	waiting := ""
	if len(queued) > 0 {
		waiting = " Waiting for an administrator's approval: " + strings.Join(slices.Sorted(maps.Keys(queued)), ", ") + "."
	}
	return fmt.Errorf("%s: GitLab did not add every user: %s. The users it does not name may have been added, so read %s before repeating the call.%s",
		operation, message, listAction, waiting)
}

// WithWriteAnswerSchema returns the spec of a member write with an output
// schema that requires the status alone. The schema reflected for the type
// requires the member's own fields as well, which an answer without the member
// does not carry.
func WithWriteAnswerSchema(spec toolutil.ActionSpec) toolutil.ActionSpec {
	schema := spec.Route.OutputSchema
	spec.Route.OutputSchema, _ = toolutil.DeriveSchema(schema, "member-write-answer", func() any {
		derived := maps.Clone(schema)
		derived["required"] = []any{"status"}
		return derived
	}).(map[string]any)
	return spec
}

// roleApprovalHint tells who ends the wait of a queued change. This server has
// no action for it: GitLab decides these requests in its Admin area.
const roleApprovalHint = "An administrator approves or rejects the request in GitLab's Admin area, under Users, Role Promotions"

// FormatWriteAnswerMarkdown renders an answer to a member write that holds no
// member: the users waiting for an administrator, or that GitLab added the
// users of the call. listHint names the action that lists the scope's members.
func FormatWriteAnswerMarkdown(answer WriteAnswer, listHint string) string {
	var b strings.Builder
	if answer.Status != WriteStatusPending {
		c := toolutil.NewCard(&b, "Members Added")
		c.Field("Status", answer.Status)
		c.Note("GitLab added the users it knows and did not send their memberships back. It skips an unknown username without saying so.")
		c.End(listHint)
		return b.String()
	}
	c := toolutil.NewCard(&b, "Waiting for Administrator Approval")
	c.Field("Status", answer.Status)
	c.Note("Nothing has changed yet for these users. If the call named others, GitLab added the ones it knows and skipped an unknown username without saying so.")
	t := c.Table("Users", "User", "Message")
	for _, username := range slices.Sorted(maps.Keys(answer.QueuedUsers)) {
		t.Row(toolutil.EscapeMdTableCell(username), toolutil.EscapeMdTableCell(answer.QueuedUsers[username]))
	}
	c.End(roleApprovalHint, listHint)
	return b.String()
}

// FormatWriteMarkdown renders the answer to adding or editing a project
// member: the member's card, or what GitLab said without it.
func FormatWriteMarkdown(v WriteOutput) string {
	if v.Output == nil {
		return FormatWriteAnswerMarkdown(v.WriteAnswer, toolutil.HintAction(actionMembersList, "see who is a member now"))
	}
	return FormatMarkdown(*v.Output)
}
