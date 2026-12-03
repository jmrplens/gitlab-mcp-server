// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package environments

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// reviewAppsPathFormat is the route that schedules a project's stopped review
// apps for deletion, with the project's escaped ID or path in its one segment.
const reviewAppsPathFormat = "projects/%s/environments/review_apps"

// The bounds GitLab declares for limit (values: 1..1000); a value outside
// them is refused with 400 before the route runs.
const (
	reviewAppsLimitMin = 1
	reviewAppsLimitMax = 1000
)

// DeleteReviewAppsInput defines parameters for scheduling a project's stopped
// review apps for deletion.
type DeleteReviewAppsInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"         jsonschema:"Project ID or URL-encoded path,required"`
	Before    string               `json:"before,omitempty"   jsonschema:"Only review apps created before this time are scheduled (ISO 8601 format). GitLab takes 30 days ago when omitted"`
	Limit     *int64               `json:"limit,omitempty"    jsonschema:"Maximum number of review apps to schedule, between 1 and 1000. GitLab takes 100 when omitted"`
	DryRun    *bool                `json:"dry_run,omitempty"  jsonschema:"When true or omitted, GitLab only reports the review apps it would schedule and schedules none. Pass false to schedule them for deletion"`
}

// reviewAppsOptions is the query of the request: NewRequest encodes the
// options of a DELETE into the query, and each is sent only when the caller
// gave it, so GitLab's own defaults apply to the rest.
type reviewAppsOptions struct {
	Before *time.Time `url:"before,omitempty"`
	Limit  *int64     `url:"limit,omitempty"`
	DryRun *bool      `url:"dry_run,omitempty"`
}

// ReviewAppOutput is one review app GitLab names in its answer, the fields of
// API::Entities::EnvironmentBasic.
type ReviewAppOutput struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	ExternalURL string `json:"external_url,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

// DeleteReviewAppsOutput is GitLab's answer to a review app deletion: the
// review apps scheduled, or that would be on a dry run, and the ones the
// caller may not delete. GitLab deletes a scheduled review app a week after
// the request.
type DeleteReviewAppsOutput struct {
	toolutil.HintableOutput
	DryRun               bool              `json:"dry_run"`
	ScheduledEntries     []ReviewAppOutput `json:"scheduled_entries"`
	UnprocessableEntries []ReviewAppOutput `json:"unprocessable_entries"`
}

// reviewAppResponse decodes one entry of the answer. client-go has no type
// for API::Entities::EnvironmentBasic on this route.
type reviewAppResponse struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Slug        string     `json:"slug"`
	ExternalURL string     `json:"external_url"`
	CreatedAt   *time.Time `json:"created_at"`
	UpdatedAt   *time.Time `json:"updated_at"`
}

// reviewAppsResponse decodes what the route answers on success.
type reviewAppsResponse struct {
	ScheduledEntries     []reviewAppResponse `json:"scheduled_entries"`
	UnprocessableEntries []reviewAppResponse `json:"unprocessable_entries"`
}

// reviewAppsNoneHint is the hint of GitLab's 400, which it answers both when
// nothing matches and when a matching review app is protected from the
// caller, and of a limit GitLab refuses.
const reviewAppsNoneHint = "GitLab schedules only stopped environments of the review/ folder created before before (30 days ago when omitted), refuses the whole request when one of them is protected from the token, and takes a limit between 1 and 1000; " +
	"stop a review app first with environment.stop, or pass a later before"

// maxUnprocessableNamed caps how many of the review apps GitLab refused are
// named in the error: a request takes up to 1000, and the first few are
// enough for a caller to see which ones and whose permission they need.
const maxUnprocessableNamed = 20

// reviewAppsRefusal decodes GitLab's 400: render_api_error! wraps the answer
// of the success path in a message object, so the review apps the token may
// not delete arrive under message.unprocessable_entries.
type reviewAppsRefusal struct {
	Message struct {
		UnprocessableEntries []reviewAppResponse `json:"unprocessable_entries"`
	} `json:"message"`
}

// unprocessableReviewApps names the review apps GitLab's 400 lists as ones
// the token may not delete, "" when err is not GitLab's answer or lists none.
// The names are GitLab-authored, so each is rendered the way every reflected
// message is, and the list is capped at [maxUnprocessableNamed].
func unprocessableReviewApps(err error) string {
	var glErr *gl.ErrorResponse
	var refusal reviewAppsRefusal
	if !errors.As(err, &glErr) || json.Unmarshal(glErr.Body, &refusal) != nil {
		return ""
	}
	entries := refusal.Message.UnprocessableEntries
	names := make([]string, 0, min(len(entries), maxUnprocessableNamed))
	for _, e := range entries[:min(len(entries), maxUnprocessableNamed)] {
		if name := toolutil.BoundedGitLabMessage(e.Name); name != "" {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	list := strings.Join(names, ", ")
	if rest := len(entries) - maxUnprocessableNamed; rest > 0 {
		list += fmt.Sprintf(" and %d more", rest)
	}
	return "the token may not delete these review apps: " + list
}

// reviewAppsPermissionHint is the hint of a permission refusal: GitLab
// answers 401 when the caller may not delete the project's environments.
const reviewAppsPermissionHint = "scheduling review apps for deletion requires the Developer role on the project"

// DeleteReviewApps schedules a project's stopped review apps for deletion,
// or with dry_run unset or true reports the ones it would schedule. client-go
// has no method for the route, so the request is built here.
func DeleteReviewApps(ctx context.Context, client *gitlabclient.Client, input DeleteReviewAppsInput) (DeleteReviewAppsOutput, error) {
	const op = "environmentDeleteReviewApps"
	if err := ctx.Err(); err != nil {
		return DeleteReviewAppsOutput{}, err
	}
	if input.ProjectID == "" {
		return DeleteReviewAppsOutput{}, errors.New(op + ": project_id is required")
	}
	if input.Limit != nil && (*input.Limit < reviewAppsLimitMin || *input.Limit > reviewAppsLimitMax) {
		return DeleteReviewAppsOutput{}, fmt.Errorf("%s: limit must be between %d and %d, got %d", op, reviewAppsLimitMin, reviewAppsLimitMax, *input.Limit)
	}
	opts := reviewAppsOptions{Limit: input.Limit, DryRun: input.DryRun}
	if err := toolutil.ParseTimeInputs(toolutil.TimeInput{Field: "before", Value: input.Before, Dest: &opts.Before}); err != nil {
		return DeleteReviewAppsOutput{}, fmt.Errorf("%s: %w", op, err)
	}

	path := fmt.Sprintf(reviewAppsPathFormat, gl.PathEscape(string(input.ProjectID)))
	req, err := client.GL().NewRequest(http.MethodDelete, path, &opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return DeleteReviewAppsOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	var answer reviewAppsResponse
	if _, err = client.GL().Do(req, &answer); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			hint := reviewAppsNoneHint
			if refused := unprocessableReviewApps(err); refused != "" {
				hint = refused + "; " + hint
			}
			return DeleteReviewAppsOutput{}, toolutil.WrapErrWithHint(op, err, hint)
		case toolutil.IsPermissionRefusal(err):
			return DeleteReviewAppsOutput{}, toolutil.WrapErrWithHint(op, err, reviewAppsPermissionHint)
		}
		return DeleteReviewAppsOutput{}, toolutil.WrapErrWithMessage(op, err)
	}
	return DeleteReviewAppsOutput{
		DryRun:               input.DryRun == nil || *input.DryRun,
		ScheduledEntries:     reviewAppOutputs(answer.ScheduledEntries),
		UnprocessableEntries: reviewAppOutputs(answer.UnprocessableEntries),
	}, nil
}

// reviewAppOutputs converts the entries of an answer, keeping an empty list
// as an empty list rather than null.
func reviewAppOutputs(entries []reviewAppResponse) []ReviewAppOutput {
	out := make([]ReviewAppOutput, 0, len(entries))
	for _, e := range entries {
		item := ReviewAppOutput{ID: e.ID, Name: e.Name, Slug: e.Slug, ExternalURL: e.ExternalURL}
		if e.CreatedAt != nil {
			item.CreatedAt = e.CreatedAt.Format(time.RFC3339)
		}
		if e.UpdatedAt != nil {
			item.UpdatedAt = e.UpdatedAt.Format(time.RFC3339)
		}
		out = append(out, item)
	}
	return out
}
