// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package organizations

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of an organization (lib/api/organizations.rb), with the
// organization ID, and the user ID where one is named, in their segments.
// client-go models none of them, so each request is built here.
const (
	organizationsPath         = "organizations"
	organizationPath          = "organizations/%d"
	organizationRestorePath   = "organizations/%d/restore"
	organizationTransferPath  = "organizations/%d/transfer_users"
	organizationUsersPath     = "organizations/%d/users"
	organizationUserPath      = "organizations/%d/users/%s"
	paramOrganizationID       = "organization_id"
	paramUserID               = "user_id"
	maxTransferredUsersPerRun = 50
)

// The operations each error is wrapped with.
const (
	opCreate        = "organization_create"
	opDelete        = "organization_delete"
	opRestore       = "organization_restore"
	opTransferUsers = "organization_transfer_users"
	opUserList      = "organization_user_list"
	opUserGet       = "organization_user_get"
	opUserAdd       = "organization_user_add"
	opUserUpdate    = "organization_user_update"
	opUserRemove    = "organization_user_remove"
)

// The access levels an organization user holds, as
// Organizations::OrganizationUser enumerates them.
var userAccessLevels = []string{"default", "owner"}

// errOneUser refuses an add that names its user in neither way or in both,
// as POST /organizations/:id/users does.
var errOneUser = errors.New("send exactly one of user_id and username to name the user")

// errNegativeUserID refuses an add whose user_id is below zero, an ID no
// user has, before anything is sent.
var errNegativeUserID = errors.New("user_id must be > 0 when it is sent")

// errNonPositiveUserID refuses a get, update or remove whose user_id is a
// number below one, which names no user by ID or by username.
var errNonPositiveUserID = errors.New("user_id must be an ID above 0 or a username")

// The hints a refusal carries. Each names what GitLab's own answer means
// for the route, since most of them answer on a self-managed instance, which
// holds the default organization only.
const (
	hintNotFound      = "verify organization_id (a self-managed instance holds the default organization, ID 1); GitLab answers 404 for an organization it does not hold"
	hintUserNotFound  = "verify organization_id (a self-managed instance holds the default organization, ID 1) and user_id; GitLab answers 404 for an organization or a user it does not hold, for a user who is not in the organization, and before 19.7 for a username in user_id"
	hintNameNotFound  = "verify organization_id (a self-managed instance holds the default organization, ID 1) and the username or user ID given; GitLab answers 404 for an organization or a user it does not hold"
	hintCreate        = "GitLab creates organizations only on GitLab.com: a self-managed instance refuses every caller with 403. On GitLab.com, path must be unique and visibility one GitLab accepts"
	hintDelete        = "only an owner of the organization can delete it, and the default organization (ID 1) cannot be deleted"
	hintRestore       = "only an administrator can restore an organization, and GitLab restores only one that was soft-deleted with group.organization_delete"
	hintTransferUsers = "only an administrator can transfer users; user_ids holds at most 50 IDs, and GitLab refuses a transfer of users who are already in the target organization"
	hintUserList      = "leave order_by out on GitLab 19.6, which names its one value id where 19.7 and later name it user_id; sort is asc or desc, and page_token must be the next_page_token of the previous response of this action, passed back unchanged; " + readUsersNote
	hintUserGet       = readUsersNote
	hintUserAdd       = "a user belongs to one organization: on a self-managed instance every user is already in the default organization, which GitLab answers with 400; adding a user requires the organization's owner role, and before GitLab 19.7 the user is named by username only"
	hintUserUpdate    = "access_level is default or owner, the last owner cannot be demoted, and changing a level requires the organization's owner role or administrator access"
	hintUserRemove    = "GitLab refuses to remove a user from their home organization, which on a self-managed instance is the default one for everybody, from the only organization they are in, and the last owner of one; removing anybody but yourself requires the organization's owner role or administrator access"
	readUsersNote     = "reading an organization's users takes an administrator of the instance or of the organization, unless the instance lets every member read them"
)

// Output is one organization as API::Entities::Organizations::Organization
// renders it.
type Output struct {
	toolutil.HintableOutput
	ID          int64  `json:"id"`
	UUID        string `json:"uuid,omitempty"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
}

// organizationResponse decodes the entity.
type organizationResponse struct {
	ID          int64      `json:"id"`
	UUID        string     `json:"uuid"`
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	Description string     `json:"description"`
	Visibility  string     `json:"visibility"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
	WebURL      string     `json:"web_url"`
	AvatarURL   string     `json:"avatar_url"`
}

// toOutput converts a decoded organization.
func toOutput(o organizationResponse) Output {
	return Output{
		ID: o.ID, UUID: o.UUID, Name: o.Name, Path: o.Path, Description: o.Description, Visibility: o.Visibility,
		CreatedAt: toolutil.RFC3339Ptr(o.CreatedAt), UpdatedAt: toolutil.RFC3339Ptr(o.UpdatedAt),
		WebURL: o.WebURL, AvatarURL: o.AvatarURL,
	}
}

// UserOutput is one user of an organization as
// API::Entities::Organizations::OrganizationUser renders it: the user's ID,
// username, whether the account is a bot, and the access level it holds in
// the organization, which GitLab 19.7 and later leave out for a caller who
// is neither an administrator nor an auditor of the instance nor an
// administrator of the organization.
type UserOutput struct {
	toolutil.HintableOutput
	UserID      int64  `json:"user_id"`
	Username    string `json:"username"`
	Bot         bool   `json:"bot"`
	AccessLevel string `json:"access_level,omitempty"`
	// OrganizationID is the organization the call named, so the card's
	// next steps can name it; GitLab does not send it.
	OrganizationID int64 `json:"organization_id"`
}

// userResponse decodes the entity. GitLab 19.7 renamed the key that carries
// the user's ID from id to user_id, so both are read.
type userResponse struct {
	ID          int64  `json:"id"`
	UserID      int64  `json:"user_id"`
	Username    string `json:"username"`
	Bot         bool   `json:"bot"`
	AccessLevel string `json:"access_level"`
}

// UserListOutput is one page of an organization's users. GitLab pages the
// list by cursor alone, so the pagination block names the next page by
// next_page_token only.
type UserListOutput struct {
	toolutil.HintableOutput
	OrganizationID int64                     `json:"organization_id"`
	Users          []UserOutput              `json:"users"`
	Pagination     toolutil.PaginationOutput `json:"pagination"`
}

// AvatarInput is an image to upload as the organization's avatar, from a
// local file or base64 content. It mirrors the group create's avatar rather
// than importing it, under C-IMPORTS.
type AvatarInput struct {
	Filename      string `json:"filename"                 jsonschema:"Avatar file name such as avatar.png, whose extension GitLab reads the image type from,required"`
	FilePath      string `json:"file_path,omitempty"      jsonschema:"Absolute path to a local image file on the MCP server filesystem. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
}

// CreateInput creates an organization.
type CreateInput struct {
	Name        string       `json:"name"                  jsonschema:"Name of the organization,required"`
	Path        string       `json:"path"                  jsonschema:"Path of the organization, unique on the instance,required"`
	Description string       `json:"description,omitempty" jsonschema:"Description of the organization"`
	Visibility  string       `json:"visibility,omitempty"  jsonschema:"Visibility of the organization: private or public. GitLab refuses internal"`
	Avatar      *AvatarInput `json:"avatar,omitempty"      jsonschema:"Avatar image to upload with the organization, from a local file or base64 content"`
}

// createBody is the body of a create without an avatar, and the form fields
// of one with an avatar.
type createBody struct {
	Name        string `json:"name"                  url:"name"`
	Path        string `json:"path"                  url:"path"`
	Description string `json:"description,omitempty" url:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty"  url:"visibility,omitempty"`
}

// OrganizationInput names one organization.
type OrganizationInput struct {
	OrganizationID int64 `json:"organization_id" jsonschema:"ID of the organization. A self-managed instance holds the default organization, ID 1,required"`
}

// TransferUsersInput moves users into an organization.
type TransferUsersInput struct {
	OrganizationID int64   `json:"organization_id" jsonschema:"ID of the organization the users are transferred to,required"`
	UserIDs        []int64 `json:"user_ids"        jsonschema:"IDs of the users to transfer, at most 50,required"`
}

// transferBody is the body of a transfer.
type transferBody struct {
	UserIDs []int64 `json:"user_ids"`
}

// UserListInput lists the users of an organization.
type UserListInput struct {
	OrganizationID int64  `json:"organization_id"      jsonschema:"ID of the organization. A self-managed instance holds the default organization, ID 1,required"`
	OrderBy        string `json:"order_by,omitempty"   jsonschema:"Field to order the users by (user_id, the default). GitLab 19.6 names the same order id and refuses this one, so leave it out there"`
	Sort           string `json:"sort,omitempty"       jsonschema:"Sort direction: asc (the default) or desc"`
	PerPage        int    `json:"per_page,omitempty"   jsonschema:"Users per page, 20 by default"`
	PageToken      string `json:"page_token,omitempty" jsonschema:"Next page of the listing: the next_page_token of the previous response of this action, passed back unchanged. Leave it empty for the first page. GitLab pages this list by cursor only, so it has no page number"`
}

// userListQuery is the query of the list, each field but the pagination left
// out when empty so GitLab applies its default. The pagination is always
// keyset: lib/api/organizations.rb accepts no other value for it, and naming
// it keeps the list paged by cursor should GitLab add another method and make
// it the default.
type userListQuery struct {
	Pagination string `url:"pagination"`
	OrderBy    string `url:"order_by,omitempty"`
	Sort       string `url:"sort,omitempty"`
	PerPage    int    `url:"per_page,omitempty"`
	Cursor     string `url:"cursor,omitempty"`
}

// keysetPagination is the one pagination the organization users list
// serves.
const keysetPagination = "keyset"

// UserAddInput adds a user, named by ID or by username, to an organization.
type UserAddInput struct {
	OrganizationID int64  `json:"organization_id"        jsonschema:"ID of the organization,required"`
	UserID         int64  `json:"user_id,omitempty"      jsonschema:"ID of the user to add. Send exactly one of user_id and username. Needs GitLab 19.7 or later"`
	Username       string `json:"username,omitempty"     jsonschema:"Username of the user to add. Send exactly one of user_id and username"`
	AccessLevel    string `json:"access_level,omitempty" jsonschema:"Access level the user gets: default (the default) or owner"`
}

// userAddBody is the body of an add.
type userAddBody struct {
	UserID      int64  `json:"user_id,omitempty"`
	Username    string `json:"username,omitempty"`
	AccessLevel string `json:"access_level,omitempty"`
}

// UserGetInput names the user to read, by ID or by username, as every path
// that names a user of an organization takes one from 19.7, the release that
// added this read.
type UserGetInput struct {
	OrganizationID int64                `json:"organization_id" jsonschema:"ID of the organization. A self-managed instance holds the default organization, ID 1,required"`
	UserID         toolutil.StringOrInt `json:"user_id"         jsonschema:"ID or username of the user,required"`
}

// UserUpdateInput changes a user's access level in an organization.
type UserUpdateInput struct {
	OrganizationID int64                `json:"organization_id" jsonschema:"ID of the organization,required"`
	UserID         toolutil.StringOrInt `json:"user_id"         jsonschema:"ID of the user, as group.organization_user_list answers it, or the username, which needs GitLab 19.7 or later,required"`
	AccessLevel    string               `json:"access_level"    jsonschema:"Access level the user gets: default or owner,required"`
}

// userUpdateBody is the body of an update.
type userUpdateBody struct {
	AccessLevel string `json:"access_level"`
}

// UserRemoveInput names the user to remove from an organization.
type UserRemoveInput struct {
	OrganizationID int64                `json:"organization_id" jsonschema:"ID of the organization,required"`
	UserID         toolutil.StringOrInt `json:"user_id"         jsonschema:"ID of the user to remove, as group.organization_user_list answers it, or the username, which needs GitLab 19.7 or later,required"`
}

// Create creates an organization, through POST /organizations. With an
// avatar the request is a multipart form; without one a JSON body.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if strings.TrimSpace(input.Name) == "" {
		return Output{}, toolutil.ErrRequiredString(opCreate, "name")
	}
	if strings.TrimSpace(input.Path) == "" {
		return Output{}, toolutil.ErrRequiredString(opCreate, "path")
	}
	if input.Avatar != nil && input.Avatar.Filename == "" {
		return Output{}, fmt.Errorf("%s: avatar.filename is required with an avatar, since GitLab reads the image type from its extension", opCreate)
	}
	body := createBody{Name: input.Name, Path: input.Path, Description: input.Description, Visibility: input.Visibility}
	req, release, err := createRequest(ctx, client, &body, input.Avatar)
	if err != nil {
		return Output{}, err
	}
	defer release()
	var created organizationResponse
	if _, err = client.GL().Do(req, &created); err != nil {
		return Output{}, refusal(opCreate, err, hintCreate)
	}
	return toOutput(created), nil
}

// createRequest builds the create: a JSON body without an avatar, and a
// multipart form whose file field is the avatar with one, with the function
// that releases the avatar's source once the request is sent.
func createRequest(ctx context.Context, client *gitlabclient.Client, body *createBody, avatar *AvatarInput) (*retryablehttp.Request, func(), error) {
	options := []gl.RequestOptionFunc{gl.WithContext(ctx)}
	if avatar == nil {
		req, err := client.GL().NewRequest(http.MethodPost, organizationsPath, body, options)
		if err != nil {
			return nil, nil, toolutil.WrapErrWithMessage(opCreate, err)
		}
		return req, func() { /* no avatar: nothing to release */ }, nil
	}
	reader, _, release, err := toolutil.OpenFileOrBase64Source(opCreate+" avatar", avatar.FilePath, avatar.ContentBase64)
	if err != nil {
		return nil, nil, err
	}
	req, err := client.GL().UploadRequest(http.MethodPost, organizationsPath, reader, avatar.Filename, gl.UploadAvatar, body, options)
	if err != nil {
		release()
		return nil, nil, toolutil.WrapErrWithMessage(opCreate, err)
	}
	return req, release, nil
}

// Delete soft-deletes an organization, through DELETE /organizations/:id.
func Delete(ctx context.Context, client *gitlabclient.Client, input OrganizationInput) error {
	if err := requireOrganization(ctx, opDelete, input.OrganizationID); err != nil {
		return err
	}
	path := fmt.Sprintf(organizationPath, input.OrganizationID)
	return sendVoid(ctx, client, opDelete, http.MethodDelete, path, nil, hintDelete)
}

// Restore restores a soft-deleted organization, through POST
// /organizations/:id/restore. Administrator only.
func Restore(ctx context.Context, client *gitlabclient.Client, input OrganizationInput) (Output, error) {
	if err := requireOrganization(ctx, opRestore, input.OrganizationID); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(organizationRestorePath, input.OrganizationID)
	req, err := client.GL().NewRequest(http.MethodPost, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErrWithMessage(opRestore, err)
	}
	var restored organizationResponse
	if _, err = client.GL().Do(req, &restored); err != nil {
		return Output{}, refusal(opRestore, err, hintRestore)
	}
	return toOutput(restored), nil
}

// TransferUsers moves users into an organization, through POST
// /organizations/:id/transfer_users. Administrator only.
func TransferUsers(ctx context.Context, client *gitlabclient.Client, input TransferUsersInput) error {
	if err := requireOrganization(ctx, opTransferUsers, input.OrganizationID); err != nil {
		return err
	}
	if len(input.UserIDs) == 0 {
		return toolutil.WrapErrWithMessage(opTransferUsers, toolutil.ErrFieldRequired("user_ids"))
	}
	if len(input.UserIDs) > maxTransferredUsersPerRun {
		return fmt.Errorf("%s: user_ids holds %d IDs, and GitLab transfers at most %d in one call", opTransferUsers, len(input.UserIDs), maxTransferredUsersPerRun)
	}
	// GitLab refuses the whole batch when one ID names no user, so an ID
	// below one is refused here, by its position, before anything is sent.
	for i, id := range input.UserIDs {
		if id <= 0 {
			return fmt.Errorf("%s: user_ids[%d] is %d, and every ID must be above 0", opTransferUsers, i, id)
		}
	}
	path := fmt.Sprintf(organizationTransferPath, input.OrganizationID)
	return sendVoid(ctx, client, opTransferUsers, http.MethodPost, path, &transferBody{UserIDs: input.UserIDs}, hintTransferUsers)
}

// ListUsers lists the users of an organization, through GET
// /organizations/:id/users. A page_token that is a next link a previous
// response published is applied whole by [toolutil.KeysetContinuation]; any
// other is a bare cursor, sent as one.
func ListUsers(ctx context.Context, client *gitlabclient.Client, input UserListInput) (UserListOutput, error) {
	if err := requireOrganization(ctx, opUserList, input.OrganizationID); err != nil {
		return UserListOutput{}, err
	}
	query := userListQuery{Pagination: keysetPagination, OrderBy: input.OrderBy, Sort: input.Sort, PerPage: input.PerPage}
	if !strings.Contains(input.PageToken, "?") {
		query.Cursor = input.PageToken
	}
	path := fmt.Sprintf(organizationUsersPath, input.OrganizationID)
	options := []gl.RequestOptionFunc{
		gl.WithContext(ctx),
		toolutil.KeysetContinuation(toolutil.KeysetPaginationInput{PageToken: input.PageToken}),
	}
	req, err := client.GL().NewRequest(http.MethodGet, path, &query, options)
	if err != nil {
		return UserListOutput{}, toolutil.WrapErr(opUserList, err)
	}
	var users []userResponse
	resp, err := client.GL().Do(req, &users)
	if err != nil {
		return UserListOutput{}, refusal(opUserList, err, hintUserList)
	}
	out := UserListOutput{OrganizationID: input.OrganizationID, Users: make([]UserOutput, len(users)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, u := range users {
		out.Users[i] = toUserOutput(u, input.OrganizationID)
	}
	return out, nil
}

// GetUser reads one user of an organization, through GET
// /organizations/:id/users/:user_id, which GitLab added in 19.7.
func GetUser(ctx context.Context, client *gitlabclient.Client, input UserGetInput) (UserOutput, error) {
	if err := requireUser(ctx, opUserGet, input.OrganizationID, input.UserID); err != nil {
		return UserOutput{}, err
	}
	user, err := sendUser(ctx, client, opUserGet, http.MethodGet, userPath(input.OrganizationID, input.UserID), nil, hintUserGet)
	if err != nil {
		return UserOutput{}, err
	}
	return toUserOutput(user, input.OrganizationID), nil
}

// AddUser adds a user to an organization, through POST
// /organizations/:id/users.
func AddUser(ctx context.Context, client *gitlabclient.Client, input UserAddInput) (UserOutput, error) {
	if err := requireOrganization(ctx, opUserAdd, input.OrganizationID); err != nil {
		return UserOutput{}, err
	}
	if input.UserID < 0 {
		return UserOutput{}, toolutil.WrapErrWithMessage(opUserAdd, errNegativeUserID)
	}
	namedByID, namedByName := input.UserID != 0, strings.TrimSpace(input.Username) != ""
	if namedByID == namedByName {
		return UserOutput{}, toolutil.WrapErrWithMessage(opUserAdd, errOneUser)
	}
	path := fmt.Sprintf(organizationUsersPath, input.OrganizationID)
	body := userAddBody{UserID: input.UserID, AccessLevel: input.AccessLevel}
	if namedByName {
		body.Username = input.Username
	}
	user, err := sendUser(ctx, client, opUserAdd, http.MethodPost, path, &body, hintUserAdd)
	if err != nil {
		return UserOutput{}, err
	}
	return toUserOutput(user, input.OrganizationID), nil
}

// UpdateUser changes a user's access level in an organization, through PUT
// /organizations/:id/users/:user_id.
func UpdateUser(ctx context.Context, client *gitlabclient.Client, input UserUpdateInput) (UserOutput, error) {
	if err := requireUser(ctx, opUserUpdate, input.OrganizationID, input.UserID); err != nil {
		return UserOutput{}, err
	}
	if strings.TrimSpace(input.AccessLevel) == "" {
		return UserOutput{}, toolutil.ErrRequiredString(opUserUpdate, "access_level")
	}
	user, err := sendUser(ctx, client, opUserUpdate, http.MethodPut, userPath(input.OrganizationID, input.UserID), &userUpdateBody{AccessLevel: input.AccessLevel}, hintUserUpdate)
	if err != nil {
		return UserOutput{}, err
	}
	return toUserOutput(user, input.OrganizationID), nil
}

// RemoveUser removes a user from an organization, through DELETE
// /organizations/:id/users/:user_id.
func RemoveUser(ctx context.Context, client *gitlabclient.Client, input UserRemoveInput) error {
	if err := requireUser(ctx, opUserRemove, input.OrganizationID, input.UserID); err != nil {
		return err
	}
	return sendVoid(ctx, client, opUserRemove, http.MethodDelete, userPath(input.OrganizationID, input.UserID), nil, hintUserRemove)
}

// userPath is the path of one user of an organization, with the user's ID or
// username escaped as the one segment it is.
func userPath(organizationID int64, userID toolutil.StringOrInt) string {
	return fmt.Sprintf(organizationUserPath, organizationID, toolutil.EscapePathSegment(userID.String()))
}

// requireOrganization refuses, before any request, a call that has ended or
// names no organization.
func requireOrganization(ctx context.Context, op string, organizationID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if organizationID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramOrganizationID)
	}
	return nil
}

// requireUser is requireOrganization for an action that names a user of the
// organization as well.
func requireUser(ctx context.Context, op string, organizationID int64, userID toolutil.StringOrInt) error {
	if err := requireOrganization(ctx, op, organizationID); err != nil {
		return err
	}
	named := strings.TrimSpace(userID.String())
	if named == "" {
		return toolutil.ErrRequiredString(op, paramUserID)
	}
	// GitLab reads a value of digits as an ID and anything else as a
	// username, and no username starts with "-" or "+", so a value that
	// reads as an integer below one names nobody either way.
	if id, err := strconv.ParseInt(named, 10, 64); err == nil && id <= 0 {
		return toolutil.WrapErrWithMessage(op, errNonPositiveUserID)
	}
	return nil
}

// sendUser sends one request that answers an organization user, and returns
// the user as GitLab answered it.
func sendUser(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any, hint string) (userResponse, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return userResponse{}, toolutil.WrapErrWithMessage(op, err)
	}
	var user userResponse
	if _, err = client.GL().Do(req, &user); err != nil {
		return userResponse{}, refusal(op, err, hint)
	}
	return user, nil
}

// sendVoid sends one request whose answer carries nothing the action
// publishes.
func sendVoid(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any, hint string) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErrWithMessage(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return refusal(op, err, hint)
	}
	return nil
}

// toUserOutput converts a decoded organization user, whose ID arrived under
// user_id or, before 19.7, under id.
func toUserOutput(u userResponse, organizationID int64) UserOutput {
	return UserOutput{UserID: cmp.Or(u.UserID, u.ID), Username: u.Username, Bot: u.Bot, AccessLevel: u.AccessLevel, OrganizationID: organizationID}
}

// refusal wraps what GitLab refused a request with: a 404 with the hint
// naming the identifiers the action sent, and any other refusal (a 400
// naming why, a 403) with the action's own hint.
func refusal(op string, err error, hint string) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, notFoundHint(op, hint))
	}
	if toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, hint)
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// notFoundHint is the hint a 404 carries, naming only the identifiers the
// action sends: the organization and the user for the three actions that put
// a user_id in the path, the organization and the name the user was given by
// for the add, the action's own hint for the create, which names no
// organization, and the organization alone for every other action.
func notFoundHint(op, hint string) string {
	if op == opUserGet || op == opUserUpdate || op == opUserRemove {
		return hintUserNotFound
	}
	if op == opUserAdd {
		return hintNameNotFound
	}
	if op == opCreate {
		return hint
	}
	return hintNotFound
}
