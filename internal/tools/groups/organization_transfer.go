// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groups

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// transferToOrganizationPathFormat is the experiment lib/api/groups.rb mounts
// to move a top-level group, with its subgroups and projects, into another
// organization. client-go models no organization route.
const transferToOrganizationPathFormat = "groups/%s/transfer_to_organization"

// transferToOrganizationHint is what a refused transfer carries: a
// self-managed instance holds one organization, so GitLab answers 400 for a
// group already in it and 404 for an organization that does not exist.
const transferToOrganizationHint = "the caller needs the Owner role on the group; GitLab answers 404 for an organization that does not exist and 400 when the group is already in it or cannot move (a self-managed instance holds one organization, the default one)"

// TransferToOrganizationInput names the group to move and the organization
// it moves to.
type TransferToOrganizationInput struct {
	GroupID        toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path of the top-level group to move,required"`
	OrganizationID int64                `json:"organization_id" jsonschema:"ID of the organization to move the group into,required"`
}

// transferToOrganizationBody is the POST body of the move.
type transferToOrganizationBody struct {
	OrganizationID int64 `json:"organization_id"`
}

// TransferToOrganization moves a group into an organization, through POST
// /groups/:id/transfer_to_organization. GitLab starts the move in the
// background and answers 202 with the group as it stands.
func TransferToOrganization(ctx context.Context, client *gitlabclient.Client, input TransferToOrganizationInput) (DetailOutput, error) {
	const op = "group_transfer_to_organization"
	if err := ctx.Err(); err != nil {
		return DetailOutput{}, err
	}
	if input.GroupID == "" {
		return DetailOutput{}, toolutil.ErrRequiredString(op, paramGroupID)
	}
	if input.OrganizationID <= 0 {
		return DetailOutput{}, toolutil.ErrRequiredInt64(op, "organization_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	body := &transferToOrganizationBody{OrganizationID: input.OrganizationID}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(transferToOrganizationPathFormat, gl.PathEscape(string(input.GroupID))), body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return DetailOutput{}, toolutil.WrapErr(op, err)
	}
	group := new(gl.Group)
	if _, err = client.GL().Do(req, group); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusBadRequest) || toolutil.IsPermissionRefusal(err) {
			return DetailOutput{}, toolutil.WrapErrWithHint(op, err, transferToOrganizationHint)
		}
		return DetailOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return groupDetail(op, group, captured)
}
