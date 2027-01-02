// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package projects

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// GetPullMirrorInput defines parameters for getting pull mirror details.
type GetPullMirrorInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
}

// pullMirrorNeedHint says what pull mirroring needs, for every refusal that may
// mean the project has none of it.
const pullMirrorNeedHint = "Pull mirroring needs " + toolutil.RegistrationFeaturesNeed

// notMirroredNextStep is what to do about a project that has no pull mirror.
const notMirroredNextStep = "configure pull mirroring first with project.pull_mirror_configure"

// pullMirrorRefusal wraps a refused pull mirror call with the hint its status
// can be right about. GitLab answers 403 both to a caller below Maintainer and
// to every caller of a project that has no pull mirroring at all, an
// administrator included, so that hint names the two causes; hint is what
// status means, and any other status carries none.
func pullMirrorRefusal(op string, err error, status int, hint string) error {
	if toolutil.IsPermissionRefusal(err) {
		return toolutil.WrapErrWithHint(op, err, "pull mirroring requires the Maintainer role or higher. "+pullMirrorNeedHint)
	}
	return toolutil.WrapErrWithStatusHint(op, err, status, hint)
}

// PullMirrorOutput holds pull mirror configuration details.
type PullMirrorOutput struct {
	toolutil.HintableOutput
	ID                               int64  `json:"id"`
	Enabled                          bool   `json:"enabled"`
	URL                              string `json:"url,omitempty"`
	UpdateStatus                     string `json:"update_status,omitempty"`
	LastError                        string `json:"last_error,omitempty"`
	LastSuccessfulUpdateAt           string `json:"last_successful_update_at,omitempty"`
	LastUpdateAt                     string `json:"last_update_at,omitempty"`
	LastUpdateStartedAt              string `json:"last_update_started_at,omitempty"`
	MirrorTriggerBuilds              bool   `json:"mirror_trigger_builds"`
	OnlyMirrorProtectedBranches      bool   `json:"only_mirror_protected_branches"`
	MirrorOverwritesDivergedBranches bool   `json:"mirror_overwrites_diverged_branches"`
	MirrorBranchRegex                string `json:"mirror_branch_regex,omitempty"`
}

func pullMirrorToOutput(m *gl.ProjectPullMirrorDetails) PullMirrorOutput {
	out := PullMirrorOutput{
		ID:                               m.ID,
		Enabled:                          m.Enabled,
		URL:                              m.URL,
		UpdateStatus:                     m.UpdateStatus,
		LastError:                        m.LastError,
		MirrorTriggerBuilds:              m.MirrorTriggerBuilds,
		OnlyMirrorProtectedBranches:      m.OnlyMirrorProtectedBranches,
		MirrorOverwritesDivergedBranches: m.MirrorOverwritesDivergedBranches,
		MirrorBranchRegex:                m.MirrorBranchRegex,
	}
	if m.LastSuccessfulUpdateAt != nil {
		out.LastSuccessfulUpdateAt = m.LastSuccessfulUpdateAt.Format(time.RFC3339)
	}
	if m.LastUpdateAt != nil {
		out.LastUpdateAt = m.LastUpdateAt.Format(time.RFC3339)
	}
	if m.LastUpdateStartedAt != nil {
		out.LastUpdateStartedAt = m.LastUpdateStartedAt.Format(time.RFC3339)
	}
	return out
}

// GetPullMirror retrieves pull mirror configuration for a project.
func GetPullMirror(ctx context.Context, client *gitlabclient.Client, input GetPullMirrorInput) (PullMirrorOutput, error) {
	if err := ctx.Err(); err != nil {
		return PullMirrorOutput{}, err
	}
	if input.ProjectID == "" {
		return PullMirrorOutput{}, errors.New("projectGetPullMirror: project_id is required")
	}
	details, _, err := client.GL().Projects.GetProjectPullMirrorDetails(string(input.ProjectID), gl.WithContext(ctx))
	if err != nil {
		if isNotMirrored(err) {
			return PullMirrorOutput{}, toolutil.WrapErrWithHint("projectGetPullMirror", err, notMirroredNextStep+", then retry project.pull_mirror_get")
		}
		return PullMirrorOutput{}, pullMirrorRefusal("projectGetPullMirror", err, http.StatusNotFound, "verify project_id with project.get")
	}
	return pullMirrorToOutput(details), nil
}

// pullMirrorSettings are the settings of a pull mirror. GitLab refuses a
// configuration that names none of them (at_least_one_of in
// ee/lib/api/project_mirror.rb), so the handler refuses one before it sends
// anything and names them.
var pullMirrorSettings = []string{
	"enabled", "url", "auth_user", "auth_password", "mirror_branch_regex",
	"mirror_trigger_builds", "only_mirror_protected_branches", "mirror_overwrites_diverged_branches",
}

// ConfigurePullMirrorInput defines parameters for configuring pull mirroring.
type ConfigurePullMirrorInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Enabled   *bool                `json:"enabled,omitempty" jsonschema:"Enable or disable pull mirroring"`
	URL       string               `json:"url,omitempty" jsonschema:"Pull mirror source URL. Do not include credentials in the URL. Unlike push mirror endpoints, pull mirroring requires auth_user and auth_password for authentication" secret:"url"`
	// The credentials and the branch regex are pointers so the empty string
	// that removes one reaches GitLab: the route keeps an empty user or
	// password as the credential (extract_credentials! compacts nil only,
	// ee/lib/api/project_mirror.rb) and stores an empty regex (issue 1306).
	AuthUser                         *string `json:"auth_user,omitempty" jsonschema:"Authentication username for the mirror URL. GitLab logs in with it in place of a user written in the URL. Over SSH with a path starting with ~ it is the account whose home the path is resolved in, so it picks the repository: sending it, also empty, to such a mirror that overwrites diverged branches needs the user's approval, as pointing the mirror at another url does. Treat as secret-adjacent and avoid logging with auth_password. Pass an empty string to remove it. Omit the field to leave it untouched"`
	AuthPassword                     *string `json:"auth_password,omitempty" jsonschema:"Authentication password or token for the mirror URL. Treat as secret: do not log or store it, and redact it in telemetry/errors. Pass an empty string to remove it. Omit the field to leave it untouched" secret:"true"`
	MirrorBranchRegex                *string `json:"mirror_branch_regex,omitempty" jsonschema:"Regex to filter branches to mirror. Pass an empty string to remove it, so every branch is mirrored. Omit the field to leave it untouched"`
	MirrorTriggerBuilds              *bool   `json:"mirror_trigger_builds,omitempty" jsonschema:"Trigger CI builds when mirror updates"`
	OnlyMirrorProtectedBranches      *bool   `json:"only_mirror_protected_branches,omitempty" jsonschema:"Only mirror protected branches"`
	MirrorOverwritesDivergedBranches *bool   `json:"mirror_overwrites_diverged_branches,omitempty" jsonschema:"Replace each diverged branch the mirror pulls with the source's version on every sync, discarding this project's own commits on it. Without it GitLab stops updating a diverged branch instead. Setting it true, also while turning the mirror off, needs the user's approval: confirm=true once they approve, or an elicitation prompt. Clearing it never does"`
	// Confirm is declared so the input schema advertises the reserved confirm
	// key and strict validation accepts it. Its value is never populated:
	// toolutil strips reserved keys before unmarshalling, so the guard reads
	// the caller's confirmation from the raw request instead.
	Confirm bool `json:"confirm,omitempty" jsonschema:"Confirms arming mirror_overwrites_diverged_branches, which discards local commits on each diverged branch the mirror pulls. Pass true only after the user approves that. Only required when this call sets it true, also while turning the mirror off, or when it enables, re-aims or changes the branch filter of a mirror that is on and has it, or one whose settings cannot be read. Sending auth_user to such a mirror whose SSH path starts with ~ re-aims it. A change of the filter asks even when it narrows, unless the mirror already pulls every branch. Without it, a client that supports elicitation is asked. With it, or when the server runs in YOLO mode, nobody is asked"`
}

// ConfigurePullMirror sets up or updates pull mirroring for a project.
//
// A configuration that arms mirror_overwrites_diverged_branches is confirmed
// first: see [confirmDivergedOverwrite] for which calls that covers and why the
// rest are not destructive.
func ConfigurePullMirror(ctx context.Context, client *gitlabclient.Client, input ConfigurePullMirrorInput) (PullMirrorOutput, error) {
	if err := ctx.Err(); err != nil {
		return PullMirrorOutput{}, err
	}
	if input.ProjectID == "" {
		return PullMirrorOutput{}, errors.New("projectConfigurePullMirror: project_id is required")
	}
	if input == (ConfigurePullMirrorInput{ProjectID: input.ProjectID, Confirm: input.Confirm}) {
		return PullMirrorOutput{}, errors.New("projectConfigurePullMirror: provide at least one setting to change: " + strings.Join(pullMirrorSettings, ", "))
	}
	if err := confirmDivergedOverwrite(ctx, client, "projectConfigurePullMirror", input); err != nil {
		return PullMirrorOutput{}, err
	}
	opts := &gl.ConfigureProjectPullMirrorOptions{
		AuthUser:          input.AuthUser,
		AuthPassword:      input.AuthPassword,
		MirrorBranchRegex: input.MirrorBranchRegex,
	}
	if input.Enabled != nil {
		opts.Enabled = input.Enabled
	}
	if input.URL != "" {
		opts.URL = &input.URL
	}
	if input.MirrorTriggerBuilds != nil {
		opts.MirrorTriggerBuilds = input.MirrorTriggerBuilds
	}
	if input.OnlyMirrorProtectedBranches != nil {
		opts.OnlyMirrorProtectedBranches = input.OnlyMirrorProtectedBranches
	}
	if input.MirrorOverwritesDivergedBranches != nil {
		opts.MirrorOverwritesDivergedBranches = input.MirrorOverwritesDivergedBranches
	}
	details, _, err := client.GL().Projects.ConfigureProjectPullMirror(string(input.ProjectID), opts, gl.WithContext(ctx))
	if err != nil {
		return PullMirrorOutput{}, pullMirrorRefusal("projectConfigurePullMirror", err, http.StatusBadRequest,
			"verify url, and send only one of only_mirror_protected_branches and mirror_branch_regex")
	}
	return pullMirrorToOutput(details), nil
}

// StartMirroringInput defines parameters for triggering a mirror pull.
type StartMirroringInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Force     bool                 `json:"force,omitempty" jsonschema:"Pull even when GitLab paused the mirror after repeated failures: true resets the failure and retries. From GitLab 19.3"`
}

// StartMirroring triggers an immediate pull mirror update for a project.
func StartMirroring(ctx context.Context, client *gitlabclient.Client, input StartMirroringInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.ProjectID == "" {
		return errors.New("projectStartMirroring: project_id is required")
	}
	_, err := client.GL().Projects.StartMirroringProject(string(input.ProjectID), gl.WithContext(ctx),
		toolutil.SendUnmodeledParams(toolutil.UnmodeledParams{"force": input.Force}))
	if err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusForbidden) && toolutil.ContainsAny(err, "on pause") {
			return toolutil.WrapErrWithHint("projectStartMirroring", err,
				"GitLab paused this mirror after repeated failures. Send force true to reset it and retry, which GitLab reads from 19.3, once project.pull_mirror_get shows what failed and it is fixed")
		}
		if isNotMirrored(err) {
			return toolutil.WrapErrWithHint("projectStartMirroring", err, notMirroredNextStep)
		}
		return pullMirrorRefusal("projectStartMirroring", err, http.StatusNotFound, "verify project_id with project.get")
	}
	return nil
}
