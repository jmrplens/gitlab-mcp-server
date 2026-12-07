// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package debiandistributions

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of a project's and a group's distributions, with the
// container's escaped ID or path, and the codename where one is named, in
// their segments. client-go models none of them, so each request is built
// here.
const (
	projectDistributionsPath   = "projects/%s/debian_distributions"
	projectDistributionPath    = "projects/%s/debian_distributions/%s"
	projectDistributionKeyPath = "projects/%s/debian_distributions/%s/key.asc"
	groupDistributionsPath     = "groups/%s/-/debian_distributions"
	groupDistributionPath      = "groups/%s/-/debian_distributions/%s"
	groupDistributionKeyPath   = "groups/%s/-/debian_distributions/%s/key.asc"
)

// The operations each error is wrapped with.
const (
	opList   = "debian_distribution_list"
	opGet    = "debian_distribution_get"
	opKey    = "debian_distribution_key_get"
	opCreate = "debian_distribution_create"
	opUpdate = "debian_distribution_update"
	opDelete = "debian_distribution_delete"
)

// paramCodename is the codename every action but the list names a
// distribution by.
const paramCodename = "codename"

// The hints a refusal carries. GitLab answers 404 while the feature flag of
// the container's kind is off, which it is by default, as it does for a
// distribution that does not exist, and for the key of one whose key the
// background job GitLab starts at the create has not generated yet; 400 for
// an attribute its validation refuses; and 401 to a token sent other than as
// PRIVATE-TOKEN, which is how an OAuth session sends its token.
const (
	hintNotFound     = "GitLab serves Debian distributions only while the debian_packages feature flag (debian_group_packages for a group) is on, which it is not by default, and only with the package registry enabled; otherwise verify the codename with the list action"
	hintKeyNotFound  = "GitLab generates a distribution's signing key in a background job it starts when the distribution is created, and answers 404 for the key until that job has run, so read it again shortly after a create; " + hintNotFound
	hintBadRequest   = "codename, suite, origin and label take letters, digits, dots and dashes; components and architectures take lowercase names (main, amd64); valid_time_duration_seconds must be at least 86400; and a codename or a suite already used by another distribution of the container is refused"
	hintUnauthorized = "the Debian distribution routes authenticate a personal access token sent as PRIVATE-TOKEN, a deploy token or a job token, and no OAuth access token; connect with a personal access token"
)

// Fields are the attributes of a distribution a create, an update and the
// list's filters share, each as lib/api/concerns/packages/
// debian_distribution_endpoints.rb declares it. A field left empty is not
// sent.
type Fields struct {
	Suite                    string   `json:"suite,omitempty"                       url:"suite,omitempty"                       jsonschema:"The Debian suite (unstable, stable), letters, digits, dots and dashes"`
	Origin                   string   `json:"origin,omitempty"                      url:"origin,omitempty"                      jsonschema:"The Debian origin written to the Release file"`
	Label                    string   `json:"label,omitempty"                       url:"label,omitempty"                       jsonschema:"The Debian label written to the Release file"`
	Version                  string   `json:"version,omitempty"                     url:"version,omitempty"                     jsonschema:"The Debian version of the distribution, such as 12"`
	Description              string   `json:"description,omitempty"                 url:"description,omitempty"                 jsonschema:"The description of the distribution"`
	ValidTimeDurationSeconds int64    `json:"valid_time_duration_seconds,omitempty" url:"valid_time_duration_seconds,omitempty" jsonschema:"Seconds before a client considers the Release file expired, at least 86400"`
	Components               []string `json:"components,omitempty"                  url:"components,comma,omitempty"            jsonschema:"The components of the distribution, such as main and contrib"`
	Architectures            []string `json:"architectures,omitempty"               url:"architectures,comma,omitempty"         jsonschema:"The architectures of the distribution, such as amd64 and arm64. GitLab adds all to every distribution"`
}

// UpdateFields are the attributes an update changes. Each is a pointer, so
// presence decides what is sent: a field left out stays as it is, and one
// given empty is sent empty for GitLab to clear or refuse.
type UpdateFields struct {
	Suite                    *string   `json:"suite,omitempty"                       jsonschema:"The Debian suite (unstable, stable), letters, digits, dots and dashes. Empty clears it"`
	Origin                   *string   `json:"origin,omitempty"                      jsonschema:"The Debian origin written to the Release file. Empty clears it"`
	Label                    *string   `json:"label,omitempty"                       jsonschema:"The Debian label written to the Release file. Empty clears it"`
	Version                  *string   `json:"version,omitempty"                     jsonschema:"The Debian version of the distribution, such as 12. Empty clears it"`
	Description              *string   `json:"description,omitempty"                 jsonschema:"The description of the distribution. Empty clears it"`
	ValidTimeDurationSeconds *int64    `json:"valid_time_duration_seconds,omitempty" jsonschema:"Seconds before a client considers the Release file expired, at least 86400"`
	Components               *[]string `json:"components,omitempty"                  jsonschema:"The components of the distribution, which replace the current ones"`
	Architectures            *[]string `json:"architectures,omitempty"               jsonschema:"The architectures of the distribution, which replace the current ones. GitLab keeps all on every distribution"`
}

// listOptions is the query of the list: the page, the codename and the
// shared attributes, each a filter.
type listOptions struct {
	Page     int    `url:"page,omitempty"`
	PerPage  int    `url:"per_page,omitempty"`
	Codename string `url:"codename,omitempty"`
	Fields
}

// createBody is the body of a create, which names the codename.
type createBody struct {
	Codename string `json:"codename"`
	Fields
}

// ProjectListInput lists a project's distributions, filtered by any
// attribute given.
type ProjectListInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	Codename  string               `json:"codename,omitempty" jsonschema:"Return only the distribution with this codename"`
	Fields
	toolutil.PaginationInput
}

// GroupListInput lists a group's distributions, filtered by any attribute
// given.
type GroupListInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id"           jsonschema:"Group ID or URL-encoded path,required"`
	Codename string               `json:"codename,omitempty" jsonschema:"Return only the distribution with this codename"`
	Fields
	toolutil.PaginationInput
}

// ProjectGetInput names one distribution of a project by its codename.
type ProjectGetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Codename  string               `json:"codename"   jsonschema:"The codename of the distribution, such as sid or bookworm,required"`
}

// GroupGetInput names one distribution of a group by its codename.
type GroupGetInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Codename string               `json:"codename" jsonschema:"The codename of the distribution, such as sid or bookworm,required"`
}

// ProjectCreateInput creates a distribution of a project.
type ProjectCreateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Codename  string               `json:"codename"   jsonschema:"The codename of the new distribution, such as sid or bookworm,required"`
	Fields
}

// GroupCreateInput creates a distribution of a group.
type GroupCreateInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Codename string               `json:"codename" jsonschema:"The codename of the new distribution, such as sid or bookworm,required"`
	Fields
}

// ProjectUpdateInput changes the distribution of a project its codename
// names.
type ProjectUpdateInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Codename  string               `json:"codename"   jsonschema:"The codename of the distribution to change, which itself cannot change,required"`
	UpdateFields
}

// GroupUpdateInput changes the distribution of a group its codename names.
type GroupUpdateInput struct {
	GroupID  toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	Codename string               `json:"codename" jsonschema:"The codename of the distribution to change, which itself cannot change,required"`
	UpdateFields
}

// Output is one distribution as API::Entities::Packages::Debian::
// Distribution renders it.
type Output struct {
	toolutil.HintableOutput
	ID                       int64    `json:"id"`
	Codename                 string   `json:"codename"`
	Suite                    string   `json:"suite,omitempty"`
	Origin                   string   `json:"origin,omitempty"`
	Label                    string   `json:"label,omitempty"`
	Version                  string   `json:"version,omitempty"`
	Description              string   `json:"description,omitempty"`
	ValidTimeDurationSeconds int64    `json:"valid_time_duration_seconds,omitempty"`
	Components               []string `json:"components"`
	Architectures            []string `json:"architectures"`
	// Group is set when the distribution is a group's, so the card's next
	// steps name the group actions; it is not published.
	Group bool `json:"-"`
}

// ListOutput is one page of distributions.
type ListOutput struct {
	toolutil.HintableOutput
	Distributions []Output                  `json:"distributions"`
	Pagination    toolutil.PaginationOutput `json:"pagination"`
	// Group is set when the page is a group's, so the table's next steps
	// name the group actions; it is not published.
	Group bool `json:"-"`
}

// KeyOutput is the ASCII-armored public key GitLab signs a distribution's
// Release file with.
type KeyOutput struct {
	toolutil.HintableOutput
	Codename  string `json:"codename"`
	PublicKey string `json:"public_key"`
	// Group is set when the distribution is a group's, so the card's next
	// step names the group action; it is not published.
	Group bool `json:"-"`
}

// groupScoped marks a distribution a group action answered as the group's,
// and passes an error through.
func groupScoped(out Output, err error) (Output, error) {
	out.Group = err == nil
	return out, err
}

// distributionResponse decodes the entity; Output carries the hint block
// the entity has no key for.
type distributionResponse struct {
	ID                       int64    `json:"id"`
	Codename                 string   `json:"codename"`
	Suite                    string   `json:"suite"`
	Origin                   string   `json:"origin"`
	Label                    string   `json:"label"`
	Version                  string   `json:"version"`
	Description              string   `json:"description"`
	ValidTimeDurationSeconds int64    `json:"valid_time_duration_seconds"`
	Components               []string `json:"components"`
	Architectures            []string `json:"architectures"`
}

// toOutput converts a decoded distribution.
func toOutput(d distributionResponse) Output {
	return Output{
		ID: d.ID, Codename: d.Codename, Suite: d.Suite, Origin: d.Origin, Label: d.Label, Version: d.Version,
		Description: d.Description, ValidTimeDurationSeconds: d.ValidTimeDurationSeconds,
		Components: d.Components, Architectures: d.Architectures,
	}
}

// ListProject lists a project's distributions, through GET
// /projects/:id/debian_distributions.
func ListProject(ctx context.Context, client *gitlabclient.Client, input ProjectListInput) (ListOutput, error) {
	if err := requireContainer(ctx, opList, "project_id", input.ProjectID); err != nil {
		return ListOutput{}, err
	}
	path := fmt.Sprintf(projectDistributionsPath, gl.PathEscape(input.ProjectID.String()))
	return list(ctx, client, path, listOptions{Page: input.Page, PerPage: input.PerPage, Codename: input.Codename, Fields: input.Fields})
}

// ListGroup lists a group's distributions, through GET
// /groups/:id/-/debian_distributions.
func ListGroup(ctx context.Context, client *gitlabclient.Client, input GroupListInput) (ListOutput, error) {
	if err := requireContainer(ctx, opList, "group_id", input.GroupID); err != nil {
		return ListOutput{}, err
	}
	path := fmt.Sprintf(groupDistributionsPath, gl.PathEscape(input.GroupID.String()))
	out, err := list(ctx, client, path, listOptions{Page: input.Page, PerPage: input.PerPage, Codename: input.Codename, Fields: input.Fields})
	out.Group = err == nil
	return out, err
}

// GetProject reads one distribution of a project, through GET
// /projects/:id/debian_distributions/:codename.
func GetProject(ctx context.Context, client *gitlabclient.Client, input ProjectGetInput) (Output, error) {
	if err := requireNamed(ctx, opGet, "project_id", input.ProjectID, input.Codename); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectDistributionPath, gl.PathEscape(input.ProjectID.String()), url.PathEscape(input.Codename))
	return send(ctx, client, opGet, http.MethodGet, path, nil)
}

// GetGroup reads one distribution of a group, through GET
// /groups/:id/-/debian_distributions/:codename.
func GetGroup(ctx context.Context, client *gitlabclient.Client, input GroupGetInput) (Output, error) {
	if err := requireNamed(ctx, opGet, "group_id", input.GroupID, input.Codename); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(groupDistributionPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.Codename))
	return groupScoped(send(ctx, client, opGet, http.MethodGet, path, nil))
}

// KeyProject reads the public key of a project's distribution, through GET
// /projects/:id/debian_distributions/:codename/key.asc.
func KeyProject(ctx context.Context, client *gitlabclient.Client, input ProjectGetInput) (KeyOutput, error) {
	if err := requireNamed(ctx, opKey, "project_id", input.ProjectID, input.Codename); err != nil {
		return KeyOutput{}, err
	}
	path := fmt.Sprintf(projectDistributionKeyPath, gl.PathEscape(input.ProjectID.String()), url.PathEscape(input.Codename))
	return readKey(ctx, client, path, input.Codename)
}

// KeyGroup reads the public key of a group's distribution, through GET
// /groups/:id/-/debian_distributions/:codename/key.asc.
func KeyGroup(ctx context.Context, client *gitlabclient.Client, input GroupGetInput) (KeyOutput, error) {
	if err := requireNamed(ctx, opKey, "group_id", input.GroupID, input.Codename); err != nil {
		return KeyOutput{}, err
	}
	path := fmt.Sprintf(groupDistributionKeyPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.Codename))
	out, err := readKey(ctx, client, path, input.Codename)
	out.Group = err == nil
	return out, err
}

// CreateProject creates a distribution of a project, through POST
// /projects/:id/debian_distributions.
func CreateProject(ctx context.Context, client *gitlabclient.Client, input ProjectCreateInput) (Output, error) {
	if err := requireNamed(ctx, opCreate, "project_id", input.ProjectID, input.Codename); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectDistributionsPath, gl.PathEscape(input.ProjectID.String()))
	return send(ctx, client, opCreate, http.MethodPost, path, createBody{Codename: input.Codename, Fields: input.Fields})
}

// CreateGroup creates a distribution of a group, through POST
// /groups/:id/-/debian_distributions.
func CreateGroup(ctx context.Context, client *gitlabclient.Client, input GroupCreateInput) (Output, error) {
	if err := requireNamed(ctx, opCreate, "group_id", input.GroupID, input.Codename); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(groupDistributionsPath, gl.PathEscape(input.GroupID.String()))
	return groupScoped(send(ctx, client, opCreate, http.MethodPost, path, createBody{Codename: input.Codename, Fields: input.Fields}))
}

// UpdateProject changes a distribution of a project, through PUT
// /projects/:id/debian_distributions/:codename. A field left out stays as
// it is.
func UpdateProject(ctx context.Context, client *gitlabclient.Client, input ProjectUpdateInput) (Output, error) {
	if err := requireNamed(ctx, opUpdate, "project_id", input.ProjectID, input.Codename); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(projectDistributionPath, gl.PathEscape(input.ProjectID.String()), url.PathEscape(input.Codename))
	return send(ctx, client, opUpdate, http.MethodPut, path, input.UpdateFields)
}

// UpdateGroup changes a distribution of a group, through PUT
// /groups/:id/-/debian_distributions/:codename. A field left out stays as
// it is.
func UpdateGroup(ctx context.Context, client *gitlabclient.Client, input GroupUpdateInput) (Output, error) {
	if err := requireNamed(ctx, opUpdate, "group_id", input.GroupID, input.Codename); err != nil {
		return Output{}, err
	}
	path := fmt.Sprintf(groupDistributionPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.Codename))
	return groupScoped(send(ctx, client, opUpdate, http.MethodPut, path, input.UpdateFields))
}

// DeleteProject deletes a distribution of a project, through DELETE
// /projects/:id/debian_distributions/:codename, which GitLab answers 202.
func DeleteProject(ctx context.Context, client *gitlabclient.Client, input ProjectGetInput) error {
	if err := requireNamed(ctx, opDelete, "project_id", input.ProjectID, input.Codename); err != nil {
		return err
	}
	path := fmt.Sprintf(projectDistributionPath, gl.PathEscape(input.ProjectID.String()), url.PathEscape(input.Codename))
	return remove(ctx, client, path)
}

// DeleteGroup deletes a distribution of a group, through DELETE
// /groups/:id/-/debian_distributions/:codename, which GitLab answers 202.
func DeleteGroup(ctx context.Context, client *gitlabclient.Client, input GroupGetInput) error {
	if err := requireNamed(ctx, opDelete, "group_id", input.GroupID, input.Codename); err != nil {
		return err
	}
	path := fmt.Sprintf(groupDistributionPath, gl.PathEscape(input.GroupID.String()), url.PathEscape(input.Codename))
	return remove(ctx, client, path)
}

// requireContainer refuses, before any request, a call that has ended or
// names no project or group.
func requireContainer(ctx context.Context, op, field string, id toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id.String() == "" {
		return toolutil.ErrRequiredString(op, field)
	}
	return nil
}

// requireNamed is requireContainer for an action that names a distribution
// by its codename as well.
func requireNamed(ctx context.Context, op, field string, id toolutil.StringOrInt, codename string) error {
	if err := requireContainer(ctx, op, field, id); err != nil {
		return err
	}
	if strings.TrimSpace(codename) == "" {
		return toolutil.ErrRequiredString(op, paramCodename)
	}
	return nil
}

// list sends the GET of a container's distributions with the query given
// and decodes one page.
func list(ctx context.Context, client *gitlabclient.Client, path string, query listOptions) (ListOutput, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, query, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(opList, err)
	}
	var found []distributionResponse
	resp, err := client.GL().Do(req, &found)
	if err != nil {
		return ListOutput{}, refusal(client, opList, err)
	}
	out := ListOutput{Distributions: make([]Output, len(found)), Pagination: toolutil.PaginationFromResponse(resp)}
	for i, d := range found {
		out.Distributions[i] = toOutput(d)
	}
	return out, nil
}

// send sends one request that answers a distribution: the GET of one, a
// create and an update, the last two with the body given.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any) (Output, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	var found distributionResponse
	if _, err = client.GL().Do(req, &found); err != nil {
		return Output{}, refusal(client, op, err)
	}
	return toOutput(found), nil
}

// readKey sends the GET of a distribution's public key, which GitLab answers
// as plain text rather than JSON.
func readKey(ctx context.Context, client *gitlabclient.Client, path, codename string) (KeyOutput, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return KeyOutput{}, toolutil.WrapErr(opKey, err)
	}
	var key bytes.Buffer
	if _, err = client.GL().Do(req, &key); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return KeyOutput{}, toolutil.WrapErrWithHint(opKey, err, hintKeyNotFound)
		}
		return KeyOutput{}, refusal(client, opKey, err)
	}
	return KeyOutput{Codename: codename, PublicKey: key.String()}, nil
}

// remove sends the DELETE of a distribution.
func remove(ctx context.Context, client *gitlabclient.Client, path string) error {
	req, err := client.GL().NewRequest(http.MethodDelete, path, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(opDelete, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return refusal(client, opDelete, err)
	}
	return nil
}

// refusal wraps what GitLab refused a request with, adding the way out the
// status names: the token kind on a 401 in a session that sends Bearer, the
// attribute rules on a 400, and the feature flag on a 404.
func refusal(client *gitlabclient.Client, op string, err error) error {
	switch {
	case client.SendsBearer() && toolutil.IsHTTPStatus(err, http.StatusUnauthorized):
		return toolutil.WrapErrWithHint(op, err, hintUnauthorized)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintBadRequest)
	default:
		return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintNotFound)
	}
}
