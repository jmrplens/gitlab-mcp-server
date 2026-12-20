// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// github_updates.go restores the updates a project imported from GitHub with
// continuous sync keeps receiving, after GitLab disconnected them because the
// personal access token was revoked or expired (GitLab 19.7,
// ee/lib/ee/api/import_github.rb). client-go does not model the route, so the
// request is built here through NewRequest. The token is sent in the body and
// never published.

package importservice

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// restoreGitHubUpdatesPath is the route of the restore.
const restoreGitHubUpdatesPath = "projects/%s/import/github/sync/restore"

// opRestoreGitHubUpdates is the operation its errors are wrapped with.
const opRestoreGitHubUpdates = "import_restore_github_updates"

// restoreGitHubUpdatesHints say what each status GitLab documents for the
// route means. A 401 is GitHub's as often as GitLab's, so its hint names
// both.
var restoreGitHubUpdatesHints = map[int]string{
	http.StatusUnauthorized:        "GitHub rejected personal_access_token, if any other action of this session still works. Create a GitHub token that can read the repository the project was imported from",
	http.StatusForbidden:           "restoring GitHub updates needs the Maintainer or Owner role on the project, and GitLab Premium or Ultimate",
	http.StatusNotFound:            "GitLab found no project of that ID or path, or the project receives no GitHub updates: only one imported with optional_stages.continuous_sync does, and the instance may be older than 19.7",
	http.StatusConflict:            "the GitHub updates are not disconnected, or another change to them is in progress",
	http.StatusUnprocessableEntity: "GitLab's message names the reason. Another token helps when the new one cannot read the GitHub repository the project was imported from or reads a different one. None does when the project was not imported with a personal access token or its import data is missing: import it again. When GitHub did not accept the request, try again later",
	http.StatusTooManyRequests:     "GitLab allows few imports and restores per minute and user. Wait before trying again",
	http.StatusServiceUnavailable:  "GitHub is not available. Try again later",
}

// RestoreGitHubUpdatesInput names the project and the token that replaces the
// one GitHub stopped accepting.
type RestoreGitHubUpdatesInput struct {
	ProjectID           toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	PersonalAccessToken string               `json:"personal_access_token" jsonschema:"New GitHub personal access token, which GitLab stores in place of the old one. Treat as secret: do not log or store it, and redact it in telemetry/errors,required" secret:"true"`
}

// GitHubUpdateState is how current one type of the project's data is.
type GitHubUpdateState struct {
	State         string `json:"state"`
	LastUpdatedAt string `json:"last_updated_at,omitempty"`
	LastCheckedAt string `json:"last_checked_at,omitempty"`
}

// GitHubUpdatesOutput is the state of a project's GitHub updates: which side
// owns the repository, whether the project is read-only for it, and how
// current each type of data is. Warning says that GitHub did not let the
// token create a webhook, so changes are checked on a schedule.
type GitHubUpdatesOutput struct {
	toolutil.HintableOutput
	State               string                       `json:"state"`
	ReadOnly            bool                         `json:"read_only"`
	FinalPassIncomplete bool                         `json:"final_pass_incomplete"`
	Data                map[string]GitHubUpdateState `json:"data,omitzero"`
	Warning             string                       `json:"warning,omitempty"`
}

// RestoreGitHubUpdates reconnects the GitHub updates of a project with a new
// personal access token, through POST
// /projects/:id/import/github/sync/restore.
func RestoreGitHubUpdates(ctx context.Context, client *gitlabclient.Client, input RestoreGitHubUpdatesInput) (GitHubUpdatesOutput, error) {
	if strings.TrimSpace(string(input.ProjectID)) == "" {
		return GitHubUpdatesOutput{}, toolutil.ErrRequiredString(opRestoreGitHubUpdates, "project_id")
	}
	if strings.TrimSpace(input.PersonalAccessToken) == "" {
		return GitHubUpdatesOutput{}, toolutil.ErrRequiredString(opRestoreGitHubUpdates, "personal_access_token")
	}
	body := map[string]string{"personal_access_token": input.PersonalAccessToken}
	req, err := client.GL().NewRequest(http.MethodPost, fmt.Sprintf(restoreGitHubUpdatesPath, gl.PathEscape(string(input.ProjectID))), body,
		[]gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return GitHubUpdatesOutput{}, toolutil.WrapErr(opRestoreGitHubUpdates, err)
	}
	var out GitHubUpdatesOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		for status, hint := range restoreGitHubUpdatesHints {
			if toolutil.IsHTTPStatus(err, status) {
				return GitHubUpdatesOutput{}, toolutil.WrapErrWithHint(opRestoreGitHubUpdates, err, hint)
			}
		}
		return GitHubUpdatesOutput{}, toolutil.WrapErrWithMessage(opRestoreGitHubUpdates, err)
	}
	if out.Data == nil {
		out.Data = map[string]GitHubUpdateState{}
	}
	return out, nil
}

// FormatGitHubUpdatesMarkdown renders the state of a project's GitHub updates
// as a card, with one row per type of data in the order of their names.
func FormatGitHubUpdatesMarkdown(out GitHubUpdatesOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "GitHub Updates")
	c.Field("State", out.State)
	c.Bool("Project is read-only", out.ReadOnly)
	c.Warn("Final pass incomplete", out.FinalPassIncomplete)
	c.Text("Warning", out.Warning)
	if len(out.Data) > 0 {
		table := c.Table("Data", "Type", "State", "Last updated", "Last checked")
		for _, name := range slices.Sorted(maps.Keys(out.Data)) {
			data := out.Data[name]
			table.Row(toolutil.EscapeMdTableCell(name), toolutil.EscapeMdTableCell(data.State),
				toolutil.FormatTime(data.LastUpdatedAt), toolutil.FormatTime(data.LastCheckedAt))
		}
	}
	c.End(toolutil.HintAction(actionProjectGet, "read the project"))
	return b.String()
}
