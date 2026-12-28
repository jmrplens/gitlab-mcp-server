// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package releases

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// CreateInput defines parameters for creating a GitLab release.
type CreateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	TagName     string               `json:"tag_name"              jsonschema:"Tag name associated with the release,required"`
	Name        *string              `json:"name,omitempty"        jsonschema:"Release title. Omit it to take the tag name. An empty string leaves the release with no title"`
	Description string               `json:"description,omitempty" jsonschema:"Release notes (Markdown supported)"`
	ReleasedAt  string               `json:"released_at,omitempty" jsonschema:"Date of the release in ISO 8601 format"`
	Ref         string               `json:"ref,omitempty"         jsonschema:"Branch or commit SHA to create tag from when tag_name does not exist. Include this when the prompt says ref/from ref"`
	Milestones  []string             `json:"milestones,omitempty"  jsonschema:"Milestone titles to associate with the release. A group milestone needs GitLab Premium"`
	TagMessage  string               `json:"tag_message,omitempty" jsonschema:"Message to use for the annotated tag (creates annotated tag instead of lightweight)"`
	Assets      *AssetsInput         `json:"assets,omitempty"      jsonschema:"Asset links to attach to the release at creation time"`

	MilestoneIDs         []int64 `json:"milestone_ids,omitempty" jsonschema:"IDs of the milestones to associate with the release, the global IDs project.milestone_list answers rather than the numbers shown in a milestone's URL. Use it in place of milestones when two milestones share a title. Send only one of the two. A group milestone needs GitLab Premium"`
	LegacyCatalogPublish bool    `json:"legacy_catalog_publish,omitempty" jsonschema:"For a project that is a CI/CD catalog resource, true publishes the release to the CI/CD catalog too on an instance that leaves that to the release job. GitLab marks it internal and plans to remove it, and by default it publishes such a release anyway, so leave it out unless the version is missing from the catalog"`
}

// AssetsInput mirrors gl.ReleaseAssetsOptions: the assets attached when
// creating a release.
type AssetsInput struct {
	Links []AssetLinkInput `json:"links,omitempty" jsonschema:"Asset links to attach to the release"`
}

// AssetLinkInput mirrors gl.ReleaseAssetLinkOptions: a single release asset
// link supplied at creation time.
type AssetLinkInput struct {
	Name            string `json:"name,omitempty"              jsonschema:"Name of the asset link as shown in the release"`
	URL             string `json:"url,omitempty"               jsonschema:"URL of the asset"`
	FilePath        string `json:"filepath,omitempty"          jsonschema:"Deprecated relative path. Prefer direct_asset_path"`
	DirectAssetPath string `json:"direct_asset_path,omitempty" jsonschema:"Relative path to direct asset link (e.g. /binaries/app.zip)"`
	LinkType        string `json:"link_type,omitempty"         jsonschema:"Asset link type: other (default), runbook, image, or package"`
}

// Output represents a GitLab release. Nested sub-objects (author, commit,
// assets, _links, milestones, evidences) mirror the corresponding client-go
// types field-for-field per the 1:1 audit policy. See shapes.go.
type Output struct {
	toolutil.HintableOutput
	TagName         string                      `json:"tag_name"`
	Name            string                      `json:"name"`
	Description     string                      `json:"description"`
	DescriptionHTML string                      `json:"description_html,omitempty"`
	CreatedAt       string                      `json:"created_at"`
	ReleasedAt      string                      `json:"released_at"`
	Author          *toolutil.AuthorOutput      `json:"author,omitempty"`
	Commit          *toolutil.CommitOutput      `json:"commit,omitempty"`
	UpcomingRelease bool                        `json:"upcoming_release,omitempty"`
	Milestones      []*toolutil.MilestoneOutput `json:"milestones,omitempty"`
	CommitPath      string                      `json:"commit_path,omitempty"`
	TagPath         string                      `json:"tag_path,omitempty"`
	Assets          *toolutil.AssetsOutput      `json:"assets,omitempty"`
	Evidences       []*toolutil.EvidenceOutput  `json:"evidences,omitempty"`
	Links           *toolutil.LinksOutput       `json:"_links,omitempty"`
	// Warnings is what POST /projects/:id/releases adds from 19.6 while the
	// release_evidence_size_limit feature flag is on: that the release's
	// evidence would exceed the size limit even without its issues. No other
	// route sends it, and client-go's Release does not model it, so it is
	// read from the captured response (ADR-0021).
	Warnings []string `json:"warnings,omitempty"`
}

// UpdateInput defines parameters for updating a release.
type UpdateInput struct {
	ProjectID   toolutil.StringOrInt `json:"project_id"            jsonschema:"Project ID or URL-encoded path,required"`
	TagName     string               `json:"tag_name"              jsonschema:"Tag name of the release,required"`
	Name        *string              `json:"name,omitempty"        jsonschema:"New release title. Pass an empty string to remove it. Omit the field to leave it untouched"`
	Description *string              `json:"description,omitempty" jsonschema:"Updated release notes. Pass an empty string to remove them. Omit the field to leave them untouched"`
	ReleasedAt  string               `json:"released_at,omitempty" jsonschema:"New release date in ISO 8601 format"`
	Milestones  []string             `json:"milestones,omitempty"  jsonschema:"Milestone titles to associate with the release. Pass [] to detach every milestone. Omit the field to leave them untouched. A group milestone needs GitLab Premium"`

	MilestoneIDs []int64 `json:"milestone_ids,omitempty" jsonschema:"IDs of the milestones the release should have, the global IDs project.milestone_list answers rather than the numbers shown in a milestone's URL. They replace the ones it has, and [] detaches every one. Use it in place of milestones when two milestones share a title. Send only one of the two. A group milestone needs GitLab Premium"`
}

// oneMilestoneList refuses a call that names a release's milestones both by
// title and by ID, as GitLab refuses it (mutually_exclusive in
// lib/api/releases.rb).
func oneMilestoneList(op string, titles []string, ids []int64) error {
	if titles != nil && ids != nil {
		return fmt.Errorf("%s: milestones and milestone_ids both name the release's milestones; send the titles or the IDs, not both", op)
	}
	return nil
}

// DeleteInput defines parameters for deleting a release.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Tag name of the release to delete,required"`
}

// GetInput defines parameters for getting a release.
type GetInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	TagName   string               `json:"tag_name"   jsonschema:"Tag name of the release,required"`

	IncludeHTMLDescription bool `json:"include_html_description,omitempty" jsonschema:"Include the description_html field rendered from the Markdown description"`
}

// GetLatestInput defines parameters for retrieving the latest release.
type GetLatestInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// ListInput defines parameters for listing releases.
type ListInput struct {
	ProjectID              toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	OrderBy                string               `json:"order_by,omitempty" jsonschema:"Order by field: released_at (default) or created_at"`
	Sort                   string               `json:"sort,omitempty"     jsonschema:"Sort direction (asc, desc)"`
	IncludeHTMLDescription bool                 `json:"include_html_description,omitempty" jsonschema:"Include the description_html field rendered from the Markdown description"`
	UpdatedAfter           string               `json:"updated_after,omitempty"  jsonschema:"Only releases updated at or after this time, an ISO 8601 timestamp such as 2026-01-01T08:30:00Z. A date such as 2026-01-01 is read as midnight UTC"`
	UpdatedBefore          string               `json:"updated_before,omitempty" jsonschema:"Only releases updated at or before this time, an ISO 8601 timestamp such as 2026-02-01T18:00:00Z. A date such as 2026-02-01 is read as midnight UTC"`
	toolutil.PaginationInput
}

// ListOutput holds a list of releases.
type ListOutput struct {
	toolutil.HintableOutput
	Releases   []Output                  `json:"releases"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ToOutput converts a GitLab API [gl.Release] to the MCP tool output
// format, formatting timestamps as RFC 3339 strings. Nested objects (author,
// commit, assets, _links, milestones, evidences) are mirrored via the
// converters in shapes.go.
func ToOutput(r *gl.Release) Output {
	out := Output{
		TagName:         r.TagName,
		Name:            r.Name,
		Description:     r.Description,
		DescriptionHTML: r.DescriptionHTML,
		Author:          releaseAuthorOutput(r.Author),
		Commit:          toolutil.NewCommitOutput(r.Commit),
		UpcomingRelease: r.UpcomingRelease,
		CommitPath:      r.CommitPath,
		TagPath:         r.TagPath,
		Assets:          toolutil.NewAssetsOutput(r.Assets),
		Milestones:      toolutil.NewMilestoneOutputs(r.Milestones),
		Evidences:       toolutil.NewEvidenceOutputs(r.Evidences),
		Links:           toolutil.NewLinksOutput(r.Links),
	}
	if r.CreatedAt != nil {
		out.CreatedAt = r.CreatedAt.Format(time.RFC3339)
	}
	if r.ReleasedAt != nil {
		out.ReleasedAt = r.ReleasedAt.Format(time.RFC3339)
	}
	return out
}

// Create creates a new release in a GitLab project for the specified tag.
// Returns the created release details or an error if the tag is not found.
func Create(ctx context.Context, client *gitlabclient.Client, input CreateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("releaseCreate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if err := oneMilestoneList("releaseCreate", input.Milestones, input.MilestoneIDs); err != nil {
		return Output{}, err
	}
	opts := &gl.CreateReleaseOptions{
		TagName: new(input.TagName),
		Name:    input.Name,
	}
	if input.Description != "" {
		opts.Description = new(toolutil.NormalizeText(input.Description))
	}
	releasedAt, err := toolutil.ParseTimeField("released_at", input.ReleasedAt)
	if err != nil {
		return Output{}, fmt.Errorf("releaseCreate: %w", err)
	}
	opts.ReleasedAt = releasedAt
	if input.Ref != "" {
		opts.Ref = new(input.Ref)
	}
	if len(input.Milestones) > 0 {
		opts.Milestones = &input.Milestones
	}
	if input.TagMessage != "" {
		opts.TagMessage = new(input.TagMessage)
	}
	opts.Assets = assetsOptions(input.Assets)
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Releases.CreateRelease(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{
			"milestone_ids": input.MilestoneIDs, "legacy_catalog_publish": input.LegacyCatalogPublish,
		}))
	if err != nil {
		return Output{}, createError(err)
	}
	var extra struct {
		Warnings []string `json:"warnings"`
	}
	if decodeErr := captured.Decode(&extra); decodeErr != nil {
		return Output{}, toolutil.WrapErr("release_create", decodeErr)
	}
	out := ToOutput(r)
	out.Warnings = extra.Warnings
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedMilestones(captured, &out)
	return out, nil
}

// createError gives a refused release create the hint that fits it. GitLab
// answers 422 "Ref is not specified" when tag_name names no existing tag and
// no ref was given to create it from, which is a missing tag rather than a
// release that already exists. The role hint is keyed on
// toolutil.IsPermissionRefusal rather than on 403, because GitLab answers a
// missing permission with 401 at some routes, while a refusal of the token itself
// names no role.
//
// The branches are separate ifs rather than the cases of one switch, because a
// coverage profile puts no block over a case expression, so mutation testing
// could not judge the conditions that decide which hint a refusal gets.
func createError(err error) error {
	const op = "releaseCreate"
	unprocessable := toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity)
	if unprocessable && toolutil.ContainsAny(err, "Ref is not specified") {
		return toolutil.WrapErrWithHint(op, err, "the tag does not exist yet. Pass ref (a branch, tag or commit SHA) to create the tag with the release, or create the tag first with tag.create")
	}
	if unprocessable || toolutil.IsHTTPStatus(err, http.StatusConflict) {
		return toolutil.WrapErrWithHint(op, err, "a release for this tag may already exist. Use release.update to modify it, or choose a different tag_name")
	}
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, "creating a release requires Developer role or higher, and for a protected tag the right to create it")
	}
	return toolutil.WrapErrWithMessage(op, err)
}

// refusedReleaseHint says what a refused update or delete of a release is
// about. doing names the write, as a gerund. Both routes authorize the release
// before anything looks at it, so a role below Developer, a protected tag the
// user may not create and a tag that has no release are one bare 403.
func refusedReleaseHint(doing string) string {
	return doing + " a release requires Developer role or higher, and for a protected tag the right to create it. GitLab refuses a tag that has no release the same way: verify tag_name with release.list"
}

// Update modifies an existing release identified by project and tag name.
// Only the fields the caller set reach GitLab.
//
// client-go's UpdateReleaseOptions writes the title and the notes without
// omitempty, so a field left nil goes out as null and GitLab stores it: the
// notes are erased and the title falls back to the tag. The request option
// takes those two keys out of the body whenever the caller did not set them
// (issue 1305).
func Update(ctx context.Context, client *gitlabclient.Client, input UpdateInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("releaseUpdate: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	if err := oneMilestoneList("releaseUpdate", input.Milestones, input.MilestoneIDs); err != nil {
		return Output{}, err
	}
	// client-go writes the title and the notes as null when they are nil, so
	// a field left out is dropped from the body, and
	// one given, "" included, is sent as given: Release validates their
	// length only, so an empty title or empty notes are values GitLab
	// stores (issue 1306).
	opts := &gl.UpdateReleaseOptions{Name: input.Name}
	var unset []string
	if input.Name == nil {
		unset = append(unset, "name")
	}
	if input.Description != nil {
		opts.Description = new(toolutil.NormalizeText(*input.Description))
	} else {
		unset = append(unset, "description")
	}
	releasedAt, err := toolutil.ParseTimeField("released_at", input.ReleasedAt)
	if err != nil {
		return Output{}, fmt.Errorf("releaseUpdate: %w", err)
	}
	opts.ReleasedAt = releasedAt
	// Presence decides, never emptiness: [] detaches every milestone (issue
	// 1306).
	if input.Milestones != nil {
		opts.Milestones = &input.Milestones
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Releases.UpdateRelease(string(input.ProjectID), input.TagName, opts, gl.WithContext(ctx),
		toolutil.EditJSONBody(toolutil.BodyEdit{Drop: unset}),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"milestone_ids": input.MilestoneIDs}))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("releaseUpdate", err, refusedReleaseHint("updating"))
		}
		return Output{}, toolutil.WrapErrWithStatusHint("releaseUpdate", err, http.StatusNotFound,
			"check the project with project.get and the Git tag with tag.get. GitLab does not update a release whose tag was deleted")
	}
	out := ToOutput(r)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedMilestones(captured, &out)
	return out, nil
}

// Delete removes a release from a GitLab project by tag name.
// Returns the deleted release details or an error if the release does not exist.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("releaseDelete: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Releases.DeleteRelease(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		if toolutil.IsPermissionRefusal(err) {
			return Output{}, toolutil.WrapErrWithHint("releaseDelete", err, refusedReleaseHint("deleting"))
		}
		return Output{}, toolutil.WrapErrWithMessage("releaseDelete", err)
	}
	out := ToOutput(r)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedMilestones(captured, &out)
	return out, nil
}

// Get retrieves a single release from a GitLab project by tag name.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("releaseGet: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Releases.GetRelease(string(input.ProjectID), input.TagName, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"include_html_description": input.IncludeHTMLDescription}))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("releaseGet", err, http.StatusNotFound,
			"verify tag_name with release.list; tag_name is case-sensitive")
	}
	out := ToOutput(r)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedMilestones(captured, &out)
	return out, nil
}

// GetLatest retrieves the latest release for a GitLab project.
func GetLatest(ctx context.Context, client *gitlabclient.Client, input GetLatestInput) (Output, error) {
	if err := ctx.Err(); err != nil {
		return Output{}, err
	}
	if input.ProjectID == "" {
		return Output{}, errors.New("releaseGetLatest: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	r, _, err := client.GL().Releases.GetLatestRelease(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		return Output{}, toolutil.WrapErrWithStatusHint("releaseGetLatest", err, http.StatusNotFound,
			"the project has no releases, or this token cannot see it. Verify project_id with project.get, and create a release with release.create")
	}
	out := ToOutput(r)
	toolutil.FillEmbeddedUsers(captured, &out)
	toolutil.FillEmbeddedMilestones(captured, &out)
	return out, nil
}

// List returns a paginated list of releases for a GitLab project.
// Results can be ordered by released_at or created_at and sorted ascending or descending.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ListOutput{}, err
	}
	if input.ProjectID == "" {
		return ListOutput{}, errors.New("releaseList: project_id is required. Use project.list to find the ID first, then pass it as project_id")
	}
	var updatedAfter, updatedBefore *time.Time
	if err := toolutil.ParseTimeInputs(
		toolutil.TimeInput{Field: "updated_after", Value: input.UpdatedAfter, Dest: &updatedAfter},
		toolutil.TimeInput{Field: "updated_before", Value: input.UpdatedBefore, Dest: &updatedBefore},
	); err != nil {
		return ListOutput{}, fmt.Errorf("releaseList: %w", err)
	}
	opts := &gl.ListReleasesOptions{}
	if input.OrderBy != "" {
		opts.OrderBy = new(input.OrderBy)
	}
	if input.Sort != "" {
		opts.Sort = new(input.Sort)
	}
	if input.IncludeHTMLDescription {
		opts.IncludeHTMLDescription = new(true)
	}
	toolutil.ApplyListOptions(&opts.ListOptions, input.PaginationInput, toolutil.KeysetPaginationInput{})
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	releases, resp, err := client.GL().Releases.ListReleases(string(input.ProjectID), opts, gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"updated_after": updatedAfter, "updated_before": updatedBefore}))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithStatusHint("releaseList", err, http.StatusNotFound,
			"verify project_id with project.get")
	}
	out := make([]Output, len(releases))
	for i, r := range releases {
		out[i] = ToOutput(r)
	}
	listed := ListOutput{Releases: out, Pagination: toolutil.PaginationFromResponse(resp)}
	toolutil.FillEmbeddedUsers(captured, &listed)
	toolutil.FillEmbeddedMilestones(captured, &listed)
	return listed, nil
}
