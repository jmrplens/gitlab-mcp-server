// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package invites

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Input types.

// ListPendingProjectInvitationsInput contains parameters for listing pending project invitations.
type ListPendingProjectInvitationsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Query     string               `json:"query,omitempty" jsonschema:"Exact email address the invitation was sent to. A name or part of an address finds nothing. All pending invitations when omitted"`
	toolutil.PaginationInput
}

// ListPendingGroupInvitationsInput contains parameters for listing pending group invitations.
type ListPendingGroupInvitationsInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Query   string               `json:"query,omitempty" jsonschema:"Exact email address the invitation was sent to. A name or part of an address finds nothing. All pending invitations when omitted"`
	toolutil.PaginationInput
}

// ProjectInvitesInput contains parameters for inviting a user to a project.
type ProjectInvitesInput struct {
	ProjectID    toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	ID           toolutil.StringOrInt `json:"id,omitempty" jsonschema:"Project ID or URL-encoded path sent in the request body (mirrors the GitLab id parameter. Usually equal to project_id)"`
	Email        string               `json:"email,omitempty" jsonschema:"Email address to invite, or several separated by commas to invite each of them (either email or user_id required)"`
	UserID       int64                `json:"user_id,omitempty" jsonschema:"User ID to invite (either email or user_id required)"`
	AccessLevel  int                  `json:"access_level" jsonschema:"Access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). A project grants no other level,required"`
	ExpiresAt    string               `json:"expires_at,omitempty" jsonschema:"Expiration date for the invitation (YYYY-MM-DD)"`
	InviteSource string               `json:"invite_source,omitempty" jsonschema:"Source of the invitation that starts the member creation process"`
	MemberRoleID int64                `json:"member_role_id,omitempty" jsonschema:"Custom role to assign the new member (Ultimate only)" tier:"ultimate"`
}

// GroupInvitesInput contains parameters for inviting a user to a group.
type GroupInvitesInput struct {
	GroupID      toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	ID           toolutil.StringOrInt `json:"id,omitempty" jsonschema:"Group ID or URL-encoded path sent in the request body (mirrors the GitLab id parameter. Usually equal to group_id)"`
	Email        string               `json:"email,omitempty" jsonschema:"Email address to invite, or several separated by commas to invite each of them (either email or user_id required)"`
	UserID       int64                `json:"user_id,omitempty" jsonschema:"User ID to invite (either email or user_id required)"`
	AccessLevel  int                  `json:"access_level" jsonschema:"Access level (5=Minimal access (only on a top-level group with a Premium or Ultimate license), 10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner). A group grants no other level,required"`
	ExpiresAt    string               `json:"expires_at,omitempty" jsonschema:"Expiration date for the invitation (YYYY-MM-DD)"`
	InviteSource string               `json:"invite_source,omitempty" jsonschema:"Source of the invitation that starts the member creation process"`
	MemberRoleID int64                `json:"member_role_id,omitempty" jsonschema:"Custom role to assign the new member (Ultimate only)" tier:"ultimate"`
}

// Output types.

// PendingInviteOutput represents a single pending invitation.
type PendingInviteOutput struct {
	InviteEmail string `json:"invite_email"`
	// InviteToken is what lib/api/entities/invitation.rb sends beside the
	// address and client-go's PendingInvite does not model: the token the
	// invitation URL is built from, exposed under no condition. It is carried
	// in the JSON and deliberately left out of the Markdown, where a rendered
	// table would paste a live credential into the conversation.
	//
	// Keeping it in the JSON is a decision rather than an oversight, taken
	// after a security review asked for its removal. GitLab sends it to any
	// caller whose token can list invitations, so dropping it here would not
	// deny anyone the value; it would only make this server misreport what the
	// endpoint returns, which this project treats as a defect of its own. The
	// Markdown exclusion is where the line is drawn: the transcript is the
	// surface a person reads without asking for it.
	InviteToken   string `json:"invite_token,omitempty"`
	CreatedAt     string `json:"created_at,omitempty"`
	AccessLevel   int    `json:"access_level"`
	ExpiresAt     string `json:"expires_at,omitempty"`
	UserName      string `json:"user_name,omitempty"`
	CreatedByName string `json:"created_by_name,omitempty"`
}

// ListPendingInvitationsOutput holds a paginated list of pending invitations.
type ListPendingInvitationsOutput struct {
	toolutil.HintableOutput
	Invitations []PendingInviteOutput     `json:"invitations"`
	Pagination  toolutil.PaginationOutput `json:"pagination"`
}

// InviteResultOutput represents the result of an invitation operation.
type InviteResultOutput struct {
	toolutil.HintableOutput
	Status  string            `json:"status"`
	Message map[string]string `json:"message,omitempty"`
	// QueuedUsers is what GitLab answers with instead of inviting outright when
	// the instance has member promotion management enabled: the username of
	// each invitee whose promotion an administrator has to approve, against the
	// reason it was queued. That setting is Ultimate on GitLab Self-Managed and
	// GitLab Dedicated only, hence the tier tag. Documented in invitations.md
	// and absent from gl.InvitesResult, so it arrives through the raw request
	// the handlers issue.
	QueuedUsers map[string]string `json:"queued_users,omitempty" tier:"ultimate"`
}

// Handlers.

// pendingInvitationsPage reads the page a pending listing answered off its
// capture, into [invitationResponse], which decodes what client-go's
// PendingInvite does and the two keys it cannot: the invite_token it does
// not model and the expiry date it decodes into a time.Time. err is the SDK
// call's, and one that is only client-go refusing that date is read past.
func pendingInvitationsPage(captured *gitlabclient.ResponseCapture, resp *gl.Response, err error, operation, notFoundHint string) (ListPendingInvitationsOutput, error) {
	if err != nil && !refusedExpiryDate(err) {
		return ListPendingInvitationsOutput{}, toolutil.WrapErrWithStatusHint(operation, err, http.StatusNotFound, notFoundHint)
	}
	var invites []invitationResponse
	if err = captured.Decode(&invites); err != nil {
		return ListPendingInvitationsOutput{}, toolutil.WrapErr(operation, err)
	}

	out := ListPendingInvitationsOutput{
		Invitations: make([]PendingInviteOutput, 0, len(invites)),
		Pagination:  toolutil.PaginationFromResponse(resp),
	}
	for i := range invites {
		out.Invitations = append(out.Invitations, toPendingInviteOutput(&invites[i].PendingInvite, invites[i].ExpiresAt, invites[i].InviteToken))
	}
	return out, nil
}

// refusedExpiryDate reports whether err is client-go refusing a page of
// pending invitations only because one carries an expiry: it decodes
// expires_at into a time.Time, which the date GitLab sends does not parse
// as. GitLab answered the page, the capture holds it, and
// [invitationResponse] reads it whole.
func refusedExpiryDate(err error) bool {
	var parseErr *time.ParseError
	return errors.As(err, &parseErr)
}

// pendingInvitationsOptions builds the query of a pending listing out of the
// fields a list handler hands it from its model-facing input: the query and
// the offset page the invitation routes declare. They declare no order_by or
// sort (lib/api/invitations.rb at v19.6.1-ee), so the listing offers neither
// (issue 1670).
func pendingInvitationsOptions(pagination toolutil.PaginationInput, query string) *gl.ListPendingInvitationsOptions {
	opts := &gl.ListPendingInvitationsOptions{}
	toolutil.ApplyListOptions(&opts.ListOptions, pagination, toolutil.KeysetPaginationInput{})
	if query != "" {
		opts.Query = new(query)
	}
	return opts
}

// ListPendingProjectInvitations returns pending invitations for a project.
func ListPendingProjectInvitations(ctx context.Context, client *gitlabclient.Client, input ListPendingProjectInvitationsInput) (ListPendingInvitationsOutput, error) {
	const operation = "project_invite_list_pending"
	if input.ProjectID == "" {
		return ListPendingInvitationsOutput{}, toolutil.WrapErrWithMessage(operation, toolutil.ErrFieldRequired("project_id"))
	}
	opts := pendingInvitationsOptions(input.PaginationInput, input.Query)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, resp, err := client.GL().Invites.ListPendingProjectInvitations(string(input.ProjectID), opts, gl.WithContext(ctx))
	return pendingInvitationsPage(captured, resp, err, operation,
		"verify project_id; listing pending invitations requires Maintainer or Owner role")
}

// ListPendingGroupInvitations returns pending invitations for a group.
func ListPendingGroupInvitations(ctx context.Context, client *gitlabclient.Client, input ListPendingGroupInvitationsInput) (ListPendingInvitationsOutput, error) {
	const operation = "group_invite_list_pending"
	if input.GroupID == "" {
		return ListPendingInvitationsOutput{}, toolutil.WrapErrWithMessage(operation, toolutil.ErrFieldRequired("group_id"))
	}
	opts := pendingInvitationsOptions(input.PaginationInput, input.Query)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, resp, err := client.GL().Invites.ListPendingGroupInvitations(string(input.GroupID), opts, gl.WithContext(ctx))
	return pendingInvitationsPage(captured, resp, err, operation,
		"verify group_id; listing pending invitations requires Owner role")
}

// applyInviteExpiresAt parses the invitation expires_at onto the SDK options,
// which carry it as a date: YYYY-MM-DD, or an RFC 3339 timestamp sent as the
// date it names. A value that does not parse refuses the call. The guard this
// replaced read only YYYY-MM-DD and dropped anything else, an RFC 3339
// timestamp included, so the membership was granted with no expiry and the
// result said success (issue 1308).
func applyInviteExpiresAt(opts *gl.InvitesOptions, expiresAt string) error {
	parsed, err := toolutil.ParseDateField("expires_at", expiresAt)
	if err != nil {
		return err
	}
	opts.ExpiresAt = parsed
	return nil
}

// invitesRequest is the documented POST body of an invitation: client-go's own
// options struct, embedded so every parameter it models keeps its spelling, plus
// the two invitations.md documents and gl.InvitesOptions does not carry.
type invitesRequest struct {
	*gl.InvitesOptions
	InviteSource string `json:"invite_source,omitempty"`
	MemberRoleID int64  `json:"member_role_id,omitempty"`
}

// invitesResultAPI is the raw-fetch superset of an invitation result: the
// status gl.InvitesResult models, the documented queued_users map it does not,
// and the message in both forms GitLab gives it. The outer Message is the one
// the decoder fills: a map of invitee to error when GitLab went through them,
// and one text, with the reason beside it, when it refused the whole call
// before it invited anybody (app/services/members/create_service.rb), which
// gl.InvitesResult cannot hold.
type invitesResultAPI struct {
	gl.InvitesResult
	Message     json.RawMessage   `json:"message"`
	Reason      string            `json:"reason"`
	QueuedUsers map[string]string `json:"queued_users"`
}

// inviteAnswer reads what GitLab answered an invitation with. It answers 201
// whatever happened, so a refusal is the status error, and then nobody was
// invited when a reason comes with it, or the invitees the message names were
// not. An answer that carries no status says nothing of what was done.
func inviteAnswer(args sendInvitationArgs, r *invitesResultAPI) (InviteResultOutput, error) {
	listActions := actionInviteListProject + " and " + actionMembersProject
	if args.requiredField == "group_id" {
		listActions = actionInviteListGroup + " and " + actionMembersGroup
	}
	var text string
	if len(r.Message) > 0 && json.Unmarshal(r.Message, &r.InvitesResult.Message) != nil {
		if err := json.Unmarshal(r.Message, &text); err != nil {
			return InviteResultOutput{}, toolutil.WrapErr(args.operation, fmt.Errorf("read GitLab's message: %w", err))
		}
	}
	switch {
	case r.Status == "error" && (r.Reason != "" || text != ""):
		return InviteResultOutput{}, fmt.Errorf("%s: GitLab refused the whole call and invited nobody: %s",
			args.operation, toolutil.BoundedGitLabMessage(cmp.Or(text, r.Reason)))
	case r.Status == "error":
		return InviteResultOutput{}, refusedInviteesError(args.operation, listActions, r)
	case r.Status == "":
		return InviteResultOutput{}, fmt.Errorf("%s: GitLab answered without saying what it did. Read %s to see who was invited before repeating the call",
			args.operation, listActions)
	}
	return toInviteResultOutputAPI(r), nil
}

// refusedInviteesError is the error for a call in which GitLab refused at
// least one invitee. It names the ones waiting for an administrator too, since
// their requests stand.
func refusedInviteesError(operation, listActions string, r *invitesResultAPI) error {
	refused := make([]string, 0, len(r.InvitesResult.Message))
	for _, invitee := range slices.Sorted(maps.Keys(r.InvitesResult.Message)) {
		refused = append(refused, invitee+": "+strings.TrimSuffix(r.InvitesResult.Message[invitee], "."))
	}
	waiting := ""
	if len(r.QueuedUsers) > 0 {
		waiting = " Waiting for an administrator's approval: " + strings.Join(slices.Sorted(maps.Keys(r.QueuedUsers)), ", ") + "."
	}
	return fmt.Errorf("%s: GitLab did not invite everybody: %s. The others may have been invited, or added if they have an account, so read %s before repeating the call.%s",
		operation, toolutil.BoundedGitLabMessage(strings.Join(refused, "; ")), listActions, waiting)
}

// projectInvitationsPath and groupInvitationsPath spell the two routes
// client-go names routeProjectsIDInvitations and routeGroupsIDInvitations.
func projectInvitationsPath(escapedID string) string {
	return fmt.Sprintf("projects/%s/invitations", escapedID)
}

func groupInvitationsPath(escapedID string) string {
	return fmt.Sprintf("groups/%s/invitations", escapedID)
}

// postInvitation issues the invitation POST and decodes the documented
// response, queued_users included.
func postInvitation(ctx context.Context, client *gitlabclient.Client, path string, body invitesRequest) (*invitesResultAPI, error) {
	req, err := client.GL().NewRequest(http.MethodPost, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	var result invitesResultAPI
	if _, doErr := client.GL().Do(req, &result); doErr != nil {
		return nil, doErr
	}
	return &result, nil
}

type sendInvitationArgs struct {
	scopeID       toolutil.StringOrInt
	operation     string
	requiredField string
	forbiddenHint string
	email         string
	userID        int64
	// expiresAt is the caller's expires_at, read onto body by runInvitation
	// before anything else is checked, so a value that does not parse is the
	// first thing a caller is told.
	expiresAt string
	body      invitesRequest
	// path formats the invitations endpoint for the scope, given the escaped
	// identifier, so the two handlers differ only in the route they name.
	path func(string) string
}

// runInvitation sends one invitation.
//
// The request is issued directly rather than through gl.InvitesService, which
// models neither the two documented body parameters nor the queued_users the
// response carries under member promotion management. The body is still built
// from client-go's own options struct, so the parameters it does model keep the
// SDK's spelling.
func runInvitation(ctx context.Context, client *gitlabclient.Client, args sendInvitationArgs) (InviteResultOutput, error) {
	if err := applyInviteExpiresAt(args.body.InvitesOptions, args.expiresAt); err != nil {
		return InviteResultOutput{}, fmt.Errorf("%s: %w", args.operation, err)
	}
	if args.scopeID == "" {
		return InviteResultOutput{}, toolutil.WrapErrWithMessage(args.operation, toolutil.ErrFieldRequired(args.requiredField))
	}
	if args.email == "" && args.userID == 0 {
		return InviteResultOutput{}, toolutil.WrapErrWithMessage(args.operation, errors.New("either email or user_id is required"))
	}

	result, err := postInvitation(ctx, client, args.path(gl.PathEscape(string(args.scopeID))), args.body)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) {
			return InviteResultOutput{}, toolutil.WrapErrWithHint(args.operation, err, args.forbiddenHint)
		}
		return InviteResultOutput{}, toolutil.WrapErrWithStatusHint(args.operation, err, http.StatusBadRequest,
			"valid access_level: "+inviteLevels(args.requiredField).Choices()+"; expires_at format: YYYY-MM-DD; user may already be a member")
	}

	return inviteAnswer(args, result)
}

// inviteLevels returns the levels the scope an invitation names grants an
// invitee, which a refusal lists: a project grants Guest to Owner, and a
// group Minimal access as well, on a top-level group with a license that
// includes it (issue 1280). The scope is told by the field that names it.
func inviteLevels(requiredField string) toolutil.AccessLevelSet {
	if requiredField == "project_id" {
		return toolutil.ProjectAccessLevels
	}
	return toolutil.GroupAccessLevels
}

// ProjectInvites invites a user to a project by email or user ID.
//
// The &gl.InvitesOptions{} literal is built here, in the handler that takes the
// model-facing ProjectInvitesInput, so every documented add-a-member POST body
// parameter (id, email, user_id, access_level, expires_at) is mapped 1:1 from a
// public input field, expires_at by [runInvitation], which parses it before it
// checks anything else. invite_source and member_role_id sit beside it on
// [invitesRequest]: invitations.md documents both and gl.InvitesOptions carries
// neither.
func ProjectInvites(ctx context.Context, client *gitlabclient.Client, input ProjectInvitesInput) (InviteResultOutput, error) {
	accessLevel := gl.AccessLevelValue(input.AccessLevel)
	opts := &gl.InvitesOptions{AccessLevel: &accessLevel}
	if input.ID != "" {
		opts.ID = string(input.ID)
	}
	if input.Email != "" {
		opts.Email = new(input.Email)
	}
	if input.UserID != 0 {
		opts.UserID = input.UserID
	}
	return runInvitation(ctx, client, sendInvitationArgs{
		scopeID:       input.ProjectID,
		operation:     "project_invite",
		requiredField: "project_id",
		forbiddenHint: "inviting users requires Maintainer or Owner role on the project",
		email:         input.Email,
		userID:        input.UserID,
		expiresAt:     input.ExpiresAt,
		body:          invitesRequest{InvitesOptions: opts, InviteSource: input.InviteSource, MemberRoleID: input.MemberRoleID},
		path:          projectInvitationsPath,
	})
}

// GroupInvites invites a user to a group by email or user ID.
//
// The &gl.InvitesOptions{} literal is built here, in the handler that takes the
// model-facing GroupInvitesInput, so every documented add-a-member POST body
// parameter (id, email, user_id, access_level, expires_at) is mapped 1:1 from a
// public input field, with invite_source and member_role_id beside it on
// [invitesRequest] for the same reason [ProjectInvites] records.
func GroupInvites(ctx context.Context, client *gitlabclient.Client, input GroupInvitesInput) (InviteResultOutput, error) {
	accessLevel := gl.AccessLevelValue(input.AccessLevel)
	opts := &gl.InvitesOptions{AccessLevel: &accessLevel}
	if input.ID != "" {
		opts.ID = string(input.ID)
	}
	if input.Email != "" {
		opts.Email = new(input.Email)
	}
	if input.UserID != 0 {
		opts.UserID = input.UserID
	}
	return runInvitation(ctx, client, sendInvitationArgs{
		scopeID:       input.GroupID,
		operation:     "group_invite",
		requiredField: "group_id",
		forbiddenHint: "inviting users requires Owner role on the group",
		email:         input.Email,
		userID:        input.UserID,
		expiresAt:     input.ExpiresAt,
		body:          invitesRequest{InvitesOptions: opts, InviteSource: input.InviteSource, MemberRoleID: input.MemberRoleID},
		path:          groupInvitationsPath,
	})
}

// Converters.

// toPendingInviteOutput converts one invitation GitLab answered to the tool
// output format, from what client-go's PendingInvite decodes and the two
// keys [invitationResponse] reads beside it: the expiry, a date written as
// GitLab sends it, and the invite token. PendingInvite's own ExpiresAt is
// never filled, since the date does not decode into it.
func toPendingInviteOutput(inv *gl.PendingInvite, expiresAt *gl.ISOTime, inviteToken string) PendingInviteOutput {
	out := PendingInviteOutput{
		InviteEmail:   inv.InviteEmail,
		InviteToken:   inviteToken,
		AccessLevel:   int(inv.AccessLevel),
		UserName:      inv.UserName,
		CreatedByName: inv.CreatedByName,
	}
	if inv.CreatedAt != nil {
		out.CreatedAt = inv.CreatedAt.Format(time.RFC3339)
	}
	if expiresAt != nil {
		out.ExpiresAt = expiresAt.String()
	}
	return out
}

// toInviteResultOutput converts the GitLab API response to the tool output format.
func toInviteResultOutput(r *gl.InvitesResult) InviteResultOutput {
	return InviteResultOutput{
		Status:  r.Status,
		Message: r.Message,
	}
}

// toInviteResultOutputAPI maps a raw-fetch [invitesResultAPI] into the output
// type. It reuses [toInviteResultOutput] for the fields the SDK models, then
// overlays the one only the raw response carries.
func toInviteResultOutputAPI(r *invitesResultAPI) InviteResultOutput {
	out := toInviteResultOutput(&r.InvitesResult)
	out.QueuedUsers = r.QueuedUsers
	return out
}
