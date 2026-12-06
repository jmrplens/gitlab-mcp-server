// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes that list where a project can be shared and transferred, its
// member import from another project and its repository size recalculation,
// none of which client-go models (lib/api/projects.rb).
const (
	shareLocationsPath     = "projects/%d/share_locations"
	transferLocationsPath  = "projects/%s/transfer_locations"
	importMembersPath      = "projects/%s/import_project_members/%d"
	repositorySizePath     = "projects/%s/repository_size"
	opShareLocationList    = "projectShareLocationList"
	opTransferLocationList = "projectTransferLocationList"
	opMemberImport         = "projectMemberImport"
	opRepositorySize       = "projectRepositorySizeRecalculate"
)

// The hints a refused request of this file carries.
const (
	hintShareLocations    = "verify project_id with project.get: GitLab takes the project by its numeric ID here"
	hintTransferLocations = "listing the namespaces a project can be transferred to needs the Owner role on the project (change_namespace)"
	hintMemberImport      = "importing members needs the Maintainer role on the target project and the Maintainer role on the source project (admin_project_member); verify source_project_id with project.get"
	hintRepositorySize    = "recalculating the repository size needs the Maintainer role on the project"
)

// hintShareLocationsEmpty is what an empty share location page says. GitLab
// never refuses that route for a missing role:
// Groups::AcceptingProjectSharesFinder returns no group unless the caller can
// admin the project and the project may be shared with groups
// (app/finders/groups/accepting_project_shares_finder.rb), so an empty page
// is where the explanation belongs.
const hintShareLocationsEmpty = "GitLab lists no group unless the caller has the Maintainer role on the project and the project may be shared with groups (the group-sharing lock of its top-level group is off); either missing answers this empty list rather than a refusal"

// LocationOutput is one group a project can be shared with or transferred
// to, as GitLab's API::Entities::PublicGroupDetails exposes it.
type LocationOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	FullName  string `json:"full_name"`
	FullPath  string `json:"full_path"`
	WebURL    string `json:"web_url,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

// LocationListOutput is one page of the groups a project can be shared with
// or transferred to.
type LocationListOutput struct {
	toolutil.HintableOutput
	Locations  []LocationOutput          `json:"locations"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
	// emptyHint is what the Markdown says when the page holds no group, for a
	// listing whose emptiness has a cause GitLab does not report.
	emptyHint string
}

// ShareLocationListInput names the project, which GitLab takes by its
// numeric ID alone here, an optional search and the page. The route declares
// no page or per_page, but its handler ends in paginate(groups)
// (lib/api/projects.rb), whose offset paginator reads both from the request,
// so GitLab answers one page and the headers of a longer list.
type ShareLocationListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"       jsonschema:"Numeric ID of the project, since GitLab's route takes no path here,required"`
	Search    string               `json:"search,omitempty" jsonschema:"Return only groups whose name or path matches"`
	toolutil.PaginationInput
}

// TransferLocationListInput names the project and an optional search.
type TransferLocationListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"       jsonschema:"Project ID or URL-encoded path,required"`
	Search    string               `json:"search,omitempty" jsonschema:"Return only namespaces whose name matches"`
	toolutil.PaginationInput
}

// locationsOutput maps the decoded groups and the page they came on.
func locationsOutput(groups []LocationOutput, resp *gl.Response) LocationListOutput {
	if groups == nil {
		groups = []LocationOutput{}
	}
	return LocationListOutput{Locations: groups, Pagination: toolutil.PaginationFromResponse(resp)}
}

// ListShareLocations lists the groups a project can be shared with, through
// GET /projects/:id/share_locations, which takes the project's numeric ID.
func ListShareLocations(ctx context.Context, client *gitlabclient.Client, input ShareLocationListInput) (LocationListOutput, error) {
	if err := ctx.Err(); err != nil {
		return LocationListOutput{}, err
	}
	id, err := input.ProjectID.Int64()
	if err != nil || id <= 0 {
		return LocationListOutput{}, fmt.Errorf("%s: project_id must be the project's numeric ID, which this GitLab route requires; read it with project.get", opShareLocationList)
	}
	query := struct {
		Search  string `url:"search,omitempty"`
		Page    int    `url:"page,omitempty"`
		PerPage int    `url:"per_page,omitempty"`
	}{Search: input.Search, Page: input.Page, PerPage: input.PerPage}
	var groups []LocationOutput
	resp, err := sendProjectRequest(ctx, client, http.MethodGet, fmt.Sprintf(shareLocationsPath, id), query, &groups)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return LocationListOutput{}, toolutil.WrapErrWithHint(opShareLocationList, err, hintShareLocations)
		}
		return LocationListOutput{}, toolutil.WrapErr(opShareLocationList, err)
	}
	out := locationsOutput(groups, resp)
	out.emptyHint = hintShareLocationsEmpty
	return out, nil
}

// ListTransferLocations lists the namespaces a project can be transferred
// to, through GET /projects/:id/transfer_locations.
func ListTransferLocations(ctx context.Context, client *gitlabclient.Client, input TransferLocationListInput) (LocationListOutput, error) {
	if err := ctx.Err(); err != nil {
		return LocationListOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return LocationListOutput{}, toolutil.ErrRequiredString(opTransferLocationList, paramProjectID)
	}
	query := struct {
		Search  string `url:"search,omitempty"`
		Page    int    `url:"page,omitempty"`
		PerPage int    `url:"per_page,omitempty"`
	}{Search: input.Search, Page: input.Page, PerPage: input.PerPage}
	var groups []LocationOutput
	resp, err := sendProjectRequest(ctx, client, http.MethodGet, fmt.Sprintf(transferLocationsPath, gl.PathEscape(string(input.ProjectID))), query, &groups)
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return LocationListOutput{}, toolutil.WrapErrWithHint(opTransferLocationList, err, hintTransferLocations)
		}
		return LocationListOutput{}, toolutil.WrapErr(opTransferLocationList, err)
	}
	return locationsOutput(groups, resp), nil
}

// MemberImportInput names the project members are imported into and the
// project they come from.
type MemberImportInput struct {
	ProjectID       toolutil.StringOrInt `json:"project_id"        jsonschema:"ID or URL-encoded path of the project the members are imported into,required"`
	SourceProjectID int64                `json:"source_project_id" jsonschema:"Numeric ID of the project whose members are imported,required"`
}

// MemberImportOutput is what GitLab answered a member import with: its
// status and, when some members could not be imported, the reason for each
// by username and the number of members it considered. GitLab sends the
// reasons as an object keyed by username, and a message of one sentence when
// the import failed as a whole.
type MemberImportOutput struct {
	toolutil.HintableOutput
	Status            string            `json:"status"`
	Message           string            `json:"message,omitempty"`
	MemberErrors      map[string]string `json:"member_errors,omitempty"`
	TotalMembersCount int64             `json:"total_members_count,omitempty"`
}

// memberImportAPI decodes the answer, whose message is a sentence or an
// object keyed by username.
type memberImportAPI struct {
	Status            string          `json:"status"`
	Message           json.RawMessage `json:"message"`
	TotalMembersCount int64           `json:"total_members_count"`
}

// output maps the answer, reading the message as whichever shape it came in.
func (a memberImportAPI) output() MemberImportOutput {
	out := MemberImportOutput{Status: a.Status, TotalMembersCount: a.TotalMembersCount}
	if len(a.Message) == 0 {
		return out
	}
	var byMember map[string]string
	if json.Unmarshal(a.Message, &byMember) == nil {
		out.MemberErrors = byMember
		return out
	}
	var text string
	if json.Unmarshal(a.Message, &text) == nil {
		out.Message = text
		return out
	}
	out.Message = string(a.Message)
	return out
}

// ImportMembers imports the members of another project into a project,
// through POST /projects/:id/import_project_members/:project_id. GitLab adds
// each member with the access level it holds in the source project.
//
// Members::ImportProjectTeamService finds the target with
// Project.find_by_id(params[:id]), so a target named by its path is answered
// 422 "Target project does not exist" even though the route resolved it; a
// path is read into the project's ID first. GitLab answers an import that
// failed, whole or for some members, with 201 and status "error", which is
// returned as an error carrying the reasons, so the result is marked as one.
func ImportMembers(ctx context.Context, client *gitlabclient.Client, input MemberImportInput) (MemberImportOutput, error) {
	if err := ctx.Err(); err != nil {
		return MemberImportOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return MemberImportOutput{}, toolutil.ErrRequiredString(opMemberImport, paramProjectID)
	}
	if input.SourceProjectID <= 0 {
		return MemberImportOutput{}, toolutil.ErrRequiredInt64(opMemberImport, "source_project_id")
	}
	target, err := memberImportTargetID(ctx, client, input.ProjectID)
	if err != nil {
		return MemberImportOutput{}, err
	}
	var answer memberImportAPI
	path := fmt.Sprintf(importMembersPath, strconv.FormatInt(target, 10), input.SourceProjectID)
	if _, err = sendProjectRequest(ctx, client, http.MethodPost, path, nil, &answer); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) || toolutil.IsPermissionRefusal(err) {
			return MemberImportOutput{}, toolutil.WrapErrWithHint(opMemberImport, err, hintMemberImport)
		}
		return MemberImportOutput{}, toolutil.WrapErrWithMessage(opMemberImport, err)
	}
	out := answer.output()
	if out.Status != "" && out.Status != memberImportSuccess {
		return MemberImportOutput{}, memberImportFailure(out)
	}
	return out, nil
}

// memberImportSuccess is the status of an import GitLab completed.
const memberImportSuccess = "success"

// memberImportFailure states an import GitLab answered with another status:
// its message, each member it could not import with the reason, and how many
// it considered.
func memberImportFailure(out MemberImportOutput) error {
	parts := make([]string, 0, len(out.MemberErrors)+1)
	if out.Message != "" {
		parts = append(parts, out.Message)
	}
	names := make([]string, 0, len(out.MemberErrors))
	for name := range out.MemberErrors {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		parts = append(parts, name+": "+out.MemberErrors[name])
	}
	return fmt.Errorf("%s: GitLab answered status %q for %d member(s) considered: %s; %s",
		opMemberImport, out.Status, out.TotalMembersCount, strings.Join(parts, "; "), hintMemberImport)
}

// memberImportTargetID answers the numeric ID of the project the members are
// imported into. A positive number sends nothing; any other value is the
// project's path and is read into its ID.
func memberImportTargetID(ctx context.Context, client *gitlabclient.Client, value toolutil.StringOrInt) (int64, error) {
	if id, err := value.Int64(); err == nil && id > 0 {
		return id, nil
	}
	//gitlab:request optional: a path is read into its ID only when the caller names the target by it, since GitLab's import service finds the target by numeric ID alone
	project, _, err := client.GL().Projects.GetProject(string(value), nil, gl.WithContext(ctx))
	if err != nil {
		return 0, toolutil.WrapErrWithStatusHint(opMemberImport, err, http.StatusNotFound,
			"no project with this path is visible to the token; check project_id, or pass the project's numeric ID")
	}
	return project.ID, nil
}

// RepositorySizeInput names the project whose repository size is
// recalculated.
type RepositorySizeInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// RecalculateRepositorySize starts the recalculation of a project's
// repository and LFS sizes, through POST /projects/:id/repository_size.
// GitLab expires the cached statistics and recounts them; project.get with
// statistics reads the result.
func RecalculateRepositorySize(ctx context.Context, client *gitlabclient.Client, input RepositorySizeInput) (toolutil.VoidOutput, error) {
	if err := ctx.Err(); err != nil {
		return toolutil.VoidOutput{}, err
	}
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return toolutil.VoidOutput{}, toolutil.ErrRequiredString(opRepositorySize, paramProjectID)
	}
	path := fmt.Sprintf(repositorySizePath, gl.PathEscape(string(input.ProjectID)))
	if _, err := sendProjectRequest(ctx, client, http.MethodPost, path, nil, nil); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return toolutil.VoidOutput{}, toolutil.WrapErrWithHint(opRepositorySize, err, hintRepositorySize)
		}
		return toolutil.VoidOutput{}, toolutil.WrapErrWithMessage(opRepositorySize, err)
	}
	return toolutil.VoidOutput{Status: statusSuccess, Message: fmt.Sprintf("Repository size recalculation started for project %s", input.ProjectID)}, nil
}
