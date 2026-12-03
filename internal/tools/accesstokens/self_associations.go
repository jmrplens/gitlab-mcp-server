// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package accesstokens

import (
	"context"
	"net/http"
	"strconv"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// selfAssociationsPath is the route that lists the groups and projects the
// personal access token authenticating the request reaches
// (lib/api/personal_access_tokens/self_information.rb). client-go has no
// method for it, so the request is built here.
const selfAssociationsPath = "personal_access_tokens/self/associations"

// selfAssociationsBadRequestHint is the hint a 400 carries: the route answers
// it to a credential that is not a personal access token, and to a
// min_access_level that is not one of GitLab's levels.
const selfAssociationsBadRequestHint = "this route answers only a personal access token, not an OAuth, job or deploy token, " +
	"and min_access_level must be one of 10, 15, 20, 25, 30, 40 or 50"

// PersonalSelfAssociationsInput filters the associations of the token that
// authenticates the request, and pages them.
type PersonalSelfAssociationsInput struct {
	MinAccessLevel int `json:"min_access_level,omitempty" jsonschema:"Return only the groups and projects where the token's user has at least this access level (10=Guest, 15=Planner, 20=Reporter, 25=Security Manager, 30=Developer, 40=Maintainer, 50=Owner)"`
	toolutil.PaginationInput
}

// AssociatedGroupOutput is one group the token reaches, as GitLab's
// API::Entities::GroupAssociationDetails answers it.
type AssociatedGroupOutput struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	WebURL         string `json:"web_url"`
	ParentID       *int64 `json:"parent_id,omitempty"`
	OrganizationID *int64 `json:"organization_id,omitempty"`
	// AccessLevels is the user's highest access level in the group, ancestors
	// included, which GitLab names in the plural and sends as one integer, or
	// null where the user holds no membership in the group's hierarchy.
	AccessLevels *int   `json:"access_levels,omitempty"`
	Visibility   string `json:"visibility,omitempty"`
}

// AssociatedProjectAccessOutput is the access the user holds to a project, as
// a direct member and through the project's group.
type AssociatedProjectAccessOutput struct {
	ProjectAccessLevel *int `json:"project_access_level,omitempty"`
	GroupAccessLevel   *int `json:"group_access_level,omitempty"`
}

// AssociatedNamespaceOutput is the namespace a project lives in, as GitLab's
// API::Entities::NamespaceBasic answers it.
type AssociatedNamespaceOutput struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Kind      string `json:"kind,omitempty"`
	FullPath  string `json:"full_path"`
	ParentID  *int64 `json:"parent_id,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
}

// AssociatedProjectOutput is one project the token reaches, as GitLab's
// API::Entities::ProjectAssociationDetails answers it.
type AssociatedProjectOutput struct {
	ID                int64                         `json:"id"`
	Name              string                        `json:"name"`
	NameWithNamespace string                        `json:"name_with_namespace"`
	Path              string                        `json:"path"`
	PathWithNamespace string                        `json:"path_with_namespace"`
	Description       string                        `json:"description,omitempty"`
	CreatedAt         string                        `json:"created_at,omitempty"`
	AccessLevels      AssociatedProjectAccessOutput `json:"access_levels"`
	Visibility        string                        `json:"visibility,omitempty"`
	WebURL            string                        `json:"web_url"`
	Namespace         *AssociatedNamespaceOutput    `json:"namespace,omitempty"`
}

// PersonalSelfAssociationsOutput is one page of the groups and projects the
// token reaches. GitLab pages both lists with the same page and per_page and
// sends the pagination headers of the second it pages, the projects, so the
// pagination is rebuilt for both lists: a page names a next page when either
// list has one, which for the groups is when their list fills the page, and
// it carries no totals, since the ones GitLab sends count the projects alone.
type PersonalSelfAssociationsOutput struct {
	toolutil.HintableOutput
	Groups     []AssociatedGroupOutput   `json:"groups"`
	Projects   []AssociatedProjectOutput `json:"projects"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// selfAssociationsResponse decodes the API::Entities::PersonalAccessTokenAssociations
// entity the route answers.
type selfAssociationsResponse struct {
	Groups   []associatedGroupResponse   `json:"groups"`
	Projects []associatedProjectResponse `json:"projects"`
}

type associatedGroupResponse struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	WebURL         string `json:"web_url"`
	ParentID       *int64 `json:"parent_id"`
	OrganizationID *int64 `json:"organization_id"`
	AccessLevels   *int   `json:"access_levels"`
	Visibility     string `json:"visibility"`
}

type associatedProjectResponse struct {
	ID                int64                         `json:"id"`
	Description       *string                       `json:"description"`
	Name              string                        `json:"name"`
	NameWithNamespace string                        `json:"name_with_namespace"`
	Path              string                        `json:"path"`
	PathWithNamespace string                        `json:"path_with_namespace"`
	CreatedAt         *time.Time                    `json:"created_at"`
	AccessLevels      AssociatedProjectAccessOutput `json:"access_levels"`
	Visibility        string                        `json:"visibility"`
	WebURL            string                        `json:"web_url"`
	Namespace         *associatedNamespaceResponse  `json:"namespace"`
}

type associatedNamespaceResponse struct {
	ID        int64   `json:"id"`
	Name      string  `json:"name"`
	Path      string  `json:"path"`
	Kind      string  `json:"kind"`
	FullPath  string  `json:"full_path"`
	ParentID  *int64  `json:"parent_id"`
	AvatarURL *string `json:"avatar_url"`
	WebURL    string  `json:"web_url"`
}

// PersonalSelfAssociations lists the groups and projects the personal access
// token authenticating the request reaches, through
// GET /personal_access_tokens/self/associations. GitLab reads them with its
// GroupsFinder and ProjectsFinder, so without min_access_level the lists hold
// every public and internal group and project the user can see as well as
// its memberships; with it, only the memberships at that level or above.
func PersonalSelfAssociations(ctx context.Context, client *gitlabclient.Client, input PersonalSelfAssociationsInput) (PersonalSelfAssociationsOutput, error) {
	const op = "personal_access_token_self_associations"
	if err := ctx.Err(); err != nil {
		return PersonalSelfAssociationsOutput{}, err
	}
	var listOptions gl.ListOptions
	toolutil.ApplyListOptions(&listOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	query := selfAssociationsQuery{ListOptions: listOptions}
	if input.MinAccessLevel != 0 {
		query.MinAccessLevel = new(input.MinAccessLevel)
	}
	req, err := client.GL().NewRequest(http.MethodGet, selfAssociationsPath, &query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return PersonalSelfAssociationsOutput{}, toolutil.WrapErr(op, err)
	}
	var associations selfAssociationsResponse
	resp, err := client.GL().Do(req, &associations)
	if err != nil {
		return PersonalSelfAssociationsOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusBadRequest, selfAssociationsBadRequestHint)
	}
	return toSelfAssociationsOutput(associations, resp, input.PerPage), nil
}

// selfAssociationsQuery is the query the route declares: min_access_level and
// the offset pagination client-go's ListOptions encodes.
type selfAssociationsQuery struct {
	gl.ListOptions
	MinAccessLevel *int `url:"min_access_level,omitempty" json:"min_access_level,omitempty"`
}

// toSelfAssociationsOutput maps the decoded entity and the response's
// pagination headers onto the output, with the pagination rebuilt by
// [selfAssociationsPagination] for both lists.
func toSelfAssociationsOutput(associations selfAssociationsResponse, resp *gl.Response, requestedPerPage int) PersonalSelfAssociationsOutput {
	out := PersonalSelfAssociationsOutput{
		Groups:     make([]AssociatedGroupOutput, 0, len(associations.Groups)),
		Projects:   make([]AssociatedProjectOutput, 0, len(associations.Projects)),
		Pagination: selfAssociationsPagination(toolutil.PaginationFromResponse(resp), len(associations.Groups), requestedPerPage),
	}
	for _, group := range associations.Groups {
		out.Groups = append(out.Groups, AssociatedGroupOutput(group))
	}
	for _, project := range associations.Projects {
		out.Projects = append(out.Projects, toAssociatedProjectOutput(project))
	}
	return out
}

// selfAssociationsDefaultPerPage is the page length GitLab's paginate applies
// when the request names none.
const selfAssociationsDefaultPerPage = 20

// selfAssociationsPagination turns the pagination of the projects, which is
// what GitLab's headers describe (self_information.rb pages the groups first
// and the projects second, and the second paginate's headers are the ones
// sent), into the pagination of the page as a whole. A groups list that fills
// the page may have more groups after it whatever the projects say, so the
// page then names the next one. The totals count the projects alone, so they
// are dropped rather than published as the size of both lists. The page
// length is the one GitLab answered with, or the one requested, or GitLab's
// default when the response named none.
func selfAssociationsPagination(projects toolutil.PaginationOutput, groups, requestedPerPage int) toolutil.PaginationOutput {
	page := projects
	page.TotalItems, page.TotalPages = 0, 0
	perPage := page.PerPage
	if perPage <= 0 {
		perPage = int64(requestedPerPage)
	}
	if perPage <= 0 {
		perPage = selfAssociationsDefaultPerPage
	}
	if int64(groups) >= perPage && page.NextPage == 0 {
		page.NextPage = max(page.Page, 1) + 1
		page.HasMore = true
	}
	return page
}

func toAssociatedProjectOutput(project associatedProjectResponse) AssociatedProjectOutput {
	out := AssociatedProjectOutput{
		ID:                project.ID,
		Name:              project.Name,
		NameWithNamespace: project.NameWithNamespace,
		Path:              project.Path,
		PathWithNamespace: project.PathWithNamespace,
		AccessLevels:      project.AccessLevels,
		Visibility:        project.Visibility,
		WebURL:            project.WebURL,
	}
	if project.Description != nil {
		out.Description = *project.Description
	}
	if project.CreatedAt != nil {
		out.CreatedAt = project.CreatedAt.Format(time.RFC3339)
	}
	if ns := project.Namespace; ns != nil {
		out.Namespace = &AssociatedNamespaceOutput{
			ID: ns.ID, Name: ns.Name, Path: ns.Path, Kind: ns.Kind, FullPath: ns.FullPath, ParentID: ns.ParentID, WebURL: ns.WebURL,
		}
		if ns.AvatarURL != nil {
			out.Namespace.AvatarURL = *ns.AvatarURL
		}
	}
	return out
}

// accessLevelCell renders an access level GitLab may send as null, the
// level's name with the number beside it, or a dash where it sent none.
func accessLevelCell(level *int) string {
	if level == nil {
		return "-"
	}
	return toolutil.AccessLevelDescription(gl.AccessLevelValue(*level)) + " (" + strconv.Itoa(*level) + ")"
}
