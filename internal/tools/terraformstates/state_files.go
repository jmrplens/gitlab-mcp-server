// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package terraformstates

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The operations the state file actions wrap their errors with.
const (
	opDownload        = "gitlab_admin_terraform_state_download"
	opDownloadVersion = "gitlab_admin_terraform_state_version_download"
	opStateWrite      = "gitlab_admin_terraform_state_write"
)

// statePathFormat is POST /projects/:id/terraform/state/:name, with the
// project's escaped ID or path and the escaped state name in its segments.
// client-go models the download of the same path but not the write, so the
// write's request is built here.
const statePathFormat = "projects/%s/terraform/state/%s"

// The hints a refused state file action carries.
const (
	hintStateDownloadTooLarge = "the state is too large to return in one MCP response; download it from GitLab directly (GET /projects/:id/terraform/state/:name)"
	hintStateNotFound         = "verify the state name with admin.terraform_state_list; the project may hold no state by that name, or the state no version with that serial"
	hintStateLocked           = "GitLab answers a write whose lock_id does not match the state's lock with 500, so the lock_id is the likely cause: a locked state takes the lock_id it was taken under, which admin.terraform_state_get shows a lock for, an unlocked state takes none, and admin.terraform_state_unlock releases a lock"
	hintStateProtected        = "a Terraform state protection rule restricts writes to this state; read it with admin.terraform_state_protection_rule_list"
	hintStateWriteRole        = "writing a Terraform state needs at least the Maintainer role in the project"
	hintStateRefused          = "GitLab stores a state only when it is valid JSON that carries a serial, the version number terraform writes, and is within the instance's maximum state size"
)

// DownloadInput names the state whose latest version is downloaded.
type DownloadInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name"       jsonschema:"Terraform state name,required"`
}

// DownloadVersionInput names one version of a state by its serial.
type DownloadVersionInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name"       jsonschema:"Terraform state name,required"`
	Serial    uint64               `json:"serial"     jsonschema:"Serial of the version to download, as admin.terraform_state_list shows the latest one,required"`
}

// StateFileOutput is one Terraform state document as GitLab stored it,
// bounded by [toolutil.MaxDownloadBytes]. The document is JSON, so it is
// published as text; a body that is not UTF-8 is published base64-encoded
// instead, and the other field is left empty.
type StateFileOutput struct {
	toolutil.HintableOutput
	ProjectID     string `json:"project_id"`
	Name          string `json:"name"`
	Serial        uint64 `json:"serial,omitempty"`
	SizeBytes     int    `json:"size_bytes"`
	Content       string `json:"content,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// Download downloads the latest version of a Terraform state through
// TerraformStates.DownloadLatest, GET /projects/:id/terraform/state/:name,
// under the shared download ceiling. GitLab answers a state that holds no
// version yet with 204 and no body, which is published as an empty document.
func Download(ctx context.Context, client *gitlabclient.Client, input DownloadInput) (StateFileOutput, error) {
	if err := requireState(ctx, opDownload, input.ProjectID, input.Name); err != nil {
		return StateFileOutput{}, err
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().TerraformStates.DownloadLatest(input.ProjectID.String(), input.Name, gl.WithContext(limited))
	if err != nil {
		return StateFileOutput{}, downloadRefusal(opDownload, err)
	}
	defer func() { _ = body.Close() }()
	return stateFile(opDownload, body, StateFileOutput{ProjectID: input.ProjectID.String(), Name: input.Name})
}

// DownloadVersion downloads one version of a Terraform state through
// TerraformStates.Download, GET
// /projects/:id/terraform/state/:name/versions/:serial, under the shared
// download ceiling.
func DownloadVersion(ctx context.Context, client *gitlabclient.Client, input DownloadVersionInput) (StateFileOutput, error) {
	if err := requireState(ctx, opDownloadVersion, input.ProjectID, input.Name); err != nil {
		return StateFileOutput{}, err
	}
	if input.Serial == 0 {
		return StateFileOutput{}, toolutil.ErrRequiredInt64(opDownloadVersion, "serial")
	}
	limited := gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes)
	body, _, err := client.GL().TerraformStates.Download(input.ProjectID.String(), input.Name, input.Serial, gl.WithContext(limited))
	if err != nil {
		return StateFileOutput{}, downloadRefusal(opDownloadVersion, err)
	}
	defer func() { _ = body.Close() }()
	return stateFile(opDownloadVersion, body, StateFileOutput{ProjectID: input.ProjectID.String(), Name: input.Name, Serial: input.Serial})
}

// stateFile reads a downloaded state under the ceiling into out.
func stateFile(op string, body io.Reader, out StateFileOutput) (StateFileOutput, error) {
	data, err := toolutil.ReadDownload(op, body, hintStateDownloadTooLarge)
	if err != nil {
		return StateFileOutput{}, err
	}
	out.SizeBytes = len(data)
	if utf8.Valid(data) {
		out.Content = string(data)
	} else {
		out.ContentBase64 = base64.StdEncoding.EncodeToString(data)
	}
	return out, nil
}

// downloadRefusal wraps what GitLab refused a download with, naming the way
// out of a state or version it does not find. client-go hands the body over
// unread, so a state above the ceiling is met by [stateFile] and never here.
func downloadRefusal(op string, err error) error {
	return toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintStateNotFound)
}

// WriteInput is a state document to store as a state's new version.
type WriteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id"        jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name"              jsonschema:"Terraform state name. A name the project does not hold yet creates the state,required"`
	State     map[string]any       `json:"state"             jsonschema:"The Terraform state document, the JSON object terraform writes, with its version, serial, lineage and resources. GitLab stores it whole as the state's new version, numbered by its serial,required" secret:"true"`
	LockID    string               `json:"lock_id,omitempty" jsonschema:"ID of the lock the state is held under. GitLab writes a locked state only when the write names its lock, and an unlocked state only when the write names none, and it answers a lock_id that does not match with 500. Leave it out for a state nobody has locked"`
}

// WriteOutput is the outcome of a state write, which GitLab answers with no
// body.
type WriteOutput struct {
	toolutil.HintableOutput
	Success bool   `json:"success"`
	Message string `json:"message"`
	Name    string `json:"name"`
}

// Write stores a state document as a Terraform state's new version, through
// POST /projects/:id/terraform/state/:name, which terraform's HTTP backend
// sends on every apply. GitLab reads the version number from the document's
// serial, so a serial already stored replaces that version. A write whose
// lock ID does not match the state's lock (a locked state written without
// its lock, or an unlocked state written with one) raises an error the route
// does not rescue, which GitLab answers with 500.
func Write(ctx context.Context, client *gitlabclient.Client, input WriteInput) (WriteOutput, error) {
	if err := requireState(ctx, opStateWrite, input.ProjectID, input.Name); err != nil {
		return WriteOutput{}, err
	}
	if len(input.State) == 0 {
		return WriteOutput{}, toolutil.ErrRequiredString(opStateWrite, "state")
	}
	path := fmt.Sprintf(statePathFormat, gl.PathEscape(input.ProjectID.String()), url.PathEscape(input.Name))
	options := []gl.RequestOptionFunc{gl.WithContext(ctx)}
	if lock := lockIDQuery(input.LockID); lock != nil {
		options = append(options, lock)
	}
	req, err := client.GL().NewRequest(http.MethodPost, path, input.State, options)
	if err != nil {
		return WriteOutput{}, toolutil.WrapErr(opStateWrite, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		return WriteOutput{}, writeRefusal(err)
	}
	return WriteOutput{Success: true, Message: fmt.Sprintf("State '%s' written", input.Name), Name: input.Name}, nil
}

// writeRefusal wraps what a write was refused with: a lock ID that does not
// match the state's lock, a protection rule (whose 403 GitLab words as one),
// a role below the one a write needs, or a document GitLab would not store.
func writeRefusal(err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusInternalServerError):
		return toolutil.WrapErrWithHint(opStateWrite, err, hintStateLocked)
	case toolutil.IsHTTPStatus(err, http.StatusForbidden) && toolutil.ContainsAny(err, "protection rule"):
		return toolutil.WrapErrWithHint(opStateWrite, err, hintStateProtected)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(opStateWrite, err, hintStateWriteRole)
	default:
		return toolutil.WrapErrWithStatusHint(opStateWrite, err, http.StatusUnprocessableEntity, hintStateRefused)
	}
}

// requireState refuses, before any request, a call that has ended or names no
// project or no state.
func requireState(ctx context.Context, op string, projectID toolutil.StringOrInt, name string) error {
	if err := requireProject(ctx, op, projectID); err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return toolutil.ErrRequiredString(op, "name")
	}
	return nil
}
