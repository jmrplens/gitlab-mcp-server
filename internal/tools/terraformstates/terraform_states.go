// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package terraformstates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	retryablehttp "github.com/hashicorp/go-retryablehttp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// List.

// ListInput contains parameters for listing Terraform states.
//
// The list offers forward paging only, first and after, as branch.rule_list
// does, and selects only the forward half of pageInfo. Project.terraformStates
// takes last and before as well; the list does not offer them, so it never
// advertises a backward page it does not select the page info for.
type ListInput struct {
	toolutil.GraphQLPaginationInput
	ProjectPath string `json:"project_path" jsonschema:"Full project path (e.g. group/project),required"`
}

// StateItem represents a Terraform state.
//
// Each field is written the way the pinned schema types it: createdAt and
// updatedAt are Time!, so they are always written, while a nullable one is
// left out when GitLab answers null, such as the lock of an unlocked state,
// rather than written as the year one. Everything of the latest version is
// left out for a state nothing has written yet, whose latestVersion is null.
// The user a version names is the one that held the state's lock when it was
// written, so a version pushed without a lock names none
// (app/models/terraform/state.rb).
// What 19.5 adds is absent on an older release, which is not asked (see
// [List]), and the versions are on the get alone. The package's tests hold
// each field to the schema.
type StateItem struct {
	toolutil.HintableOutput
	Name                   string   `json:"name"`
	LatestSerial           uint64   `json:"latest_serial,omitempty"`
	DownloadPath           string   `json:"download_path,omitempty"`
	LatestVersionCreatedAt string   `json:"latest_version_created_at,omitempty"`
	LatestVersionUpdatedAt string   `json:"latest_version_updated_at,omitempty"`
	LatestVersionCreatedBy *UserRef `json:"latest_version_created_by,omitempty"`
	LatestVersionJob       *JobRef  `json:"latest_version_job,omitempty"`
	CreatedAt              string   `json:"created_at"`
	UpdatedAt              string   `json:"updated_at"`
	LockedAt               string   `json:"locked_at,omitempty"`
	LockedBy               *UserRef `json:"locked_by,omitempty"`
	DeletedAt              string   `json:"deleted_at,omitempty"`
	PermanentDeletionAt    string   `json:"permanent_deletion_at,omitempty"`
	ProtectionRuleExists   *bool    `json:"protection_rule_exists,omitempty"`

	Versions           []VersionItem                            `json:"versions,omitempty"`
	VersionsPagination *toolutil.GraphQLForwardPaginationOutput `json:"versions_pagination,omitempty"`

	// versionsNulled counts the versions of the page GitLab answered null,
	// which Versions leaves out and the card names.
	versionsNulled int
	// partial is GitLab's account of a state it answered beside errors, which
	// the card names, and empty for one answered without any.
	partial string
}

// UserRef is a user a state names: who holds its lock, or who wrote a version.
type UserRef struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	WebURL   string `json:"web_url"`
}

// JobRef is the CI/CD job that wrote a version, absent for a version written
// outside a job or by a job the token may not read.
type JobRef struct {
	ID      int64  `json:"id"`
	Name    string `json:"name,omitempty"`
	WebPath string `json:"web_path,omitempty"`
}

// VersionItem is one version of a state.
type VersionItem struct {
	Serial       uint64   `json:"serial,omitempty"`
	DownloadPath string   `json:"download_path,omitempty"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
	CreatedBy    *UserRef `json:"created_by,omitempty"`
	Job          *JobRef  `json:"job,omitempty"`
}

// ListOutput contains one page of a project's Terraform states, how many
// states the project holds and where the next page starts.
type ListOutput struct {
	toolutil.HintableOutput
	States     []StateItem                             `json:"states"`
	Count      int                                     `json:"count"`
	Pagination toolutil.GraphQLForwardPaginationOutput `json:"pagination"`

	// partial is GitLab's account of a page it answered in part, empty for a
	// page answered whole, and the formatter's to name.
	partial string
}

// listOperation labels every error the list reports.
const listOperation = "gitlab_list_terraform_states"

// listNotFoundHint is what a caller can check when GitLab answers no project.
// It names no role: GitLab answers a caller who may not read the states of a
// project with an empty list rather than with no project.
const listNotFoundHint = "verify project_path with project.get; GitLab answers no project for a path that does not exist and for a project the token cannot see"

// Get.

// GetInput contains parameters for getting a single Terraform state.
type GetInput struct {
	ProjectPath   string `json:"project_path" jsonschema:"Full project path (e.g. group/project),required"`
	Name          string `json:"name" jsonschema:"Terraform state name,required"`
	VersionsFirst *int   `json:"versions_first,omitempty" jsonschema:"How many of the state's versions to return, newest first (default 20, max 100). Needs GitLab 19.5"`
	VersionsAfter string `json:"versions_after,omitempty" jsonschema:"Cursor of the next page of versions, from versions_pagination.end_cursor of the previous answer. Needs GitLab 19.5"`
}

// getOperation labels every error the get reports.
const getOperation = "gitlab_get_terraform_state"

// getNotFoundHint is what a caller can check when GitLab finds no such state.
const getNotFoundHint = "verify state name with admin.terraform_state_list; the state may not exist for this project"

// Delete.

// DeleteInput contains parameters for deleting a Terraform state.
type DeleteInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name" jsonschema:"Terraform state name,required"`
}

// deleteOperation labels every error the delete reports.
const deleteOperation = "gitlab_delete_terraform_state"

// Delete removes a Terraform state, after reading it to refuse a locked one.
//
// GitLab answers the REST delete of a locked state with 200 and deletes
// nothing, so sending it reported a delete that never
// happened. Only the GraphQL state carries the lock, and its project field
// takes a full path, so a numeric project_id is looked up first.
func Delete(ctx context.Context, client *gitlabclient.Client, input DeleteInput) error {
	path, err := stateProjectPath(ctx, client, input.ProjectID)
	if err != nil {
		return toolutil.WrapErrWithStatusHint(deleteOperation, err, http.StatusNotFound,
			"verify project_id with project.get")
	}
	//gitlab:request mandatory: the state is read before the delete on every call, since only its GraphQL fields say whether it is locked, and GitLab answers the delete of a locked state as done without doing it
	state, _, err := client.GL().TerraformStates.Get(path, input.Name, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint(deleteOperation, err, http.StatusNotFound,
			"verify the state name with admin.terraform_state_list; the state may not exist for this project")
	}
	if !state.LockedAt.IsZero() {
		locked := fmt.Errorf("state %q has been locked since %s, and GitLab answers the delete of a locked state as done without deleting it",
			input.Name, toolutil.RFC3339(state.LockedAt))
		return toolutil.WrapErrWithHint(deleteOperation, locked, "release the lock with admin.terraform_state_unlock, then delete the state")
	}
	//gitlab:request mandatory: the delete itself, sent once the read found the state unlocked
	_, err = client.GL().TerraformStates.Delete(string(input.ProjectID), input.Name, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint(deleteOperation, err, http.StatusForbidden,
			"deleting Terraform states requires Maintainer role; deletion is irreversible. All versions are removed")
	}
	return nil
}

// stateProjectPath is the full path GitLab's GraphQL project field needs for
// project_id: the path itself, URL-encoded or not, or for a numeric ID the
// path GitLab answers the project with.
func stateProjectPath(ctx context.Context, client *gitlabclient.Client, projectID toolutil.StringOrInt) (string, error) {
	if _, err := projectID.Int64(); err != nil {
		path, unescapeErr := url.PathUnescape(string(projectID))
		if unescapeErr != nil {
			return "", fmt.Errorf("project_id %q is neither an ID nor a path: %w", projectID, unescapeErr)
		}
		return path, nil
	}
	//gitlab:request mandatory: a numeric project_id is looked up on every call that names one, since the GraphQL project field takes no ID
	project, _, err := client.GL().Projects.GetProject(string(projectID), nil, gl.WithContext(ctx))
	if err != nil {
		return "", err
	}
	return project.PathWithNamespace, nil
}

// DeleteVersion.

// DeleteVersionInput contains parameters for deleting a Terraform state version.
type DeleteVersionInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name" jsonschema:"Terraform state name,required"`
	Serial    uint64               `json:"serial" jsonschema:"State version serial number,required"`
}

// DeleteVersion removes a specific version of a Terraform state.
//
// A 404 means the project has no state by that name or the state no version
// with that serial, and the hint says that and nothing more. It used to add
// that the latest version cannot be deleted, which GitLab does not enforce:
// 19.4.2 answers a delete of the latest version 204 and deletes it, whether or
// not the state is locked.
func DeleteVersion(ctx context.Context, client *gitlabclient.Client, input DeleteVersionInput) error {
	_, err := client.GL().TerraformStates.DeleteVersion(string(input.ProjectID), input.Name, input.Serial, gl.WithContext(ctx))
	if err != nil {
		return toolutil.WrapErrWithStatusHint("gitlab_delete_terraform_state_version", err, http.StatusNotFound,
			"the project has no state by that name, or the state no version with that serial; verify the state name with admin.terraform_state_list, which shows each state's latest serial")
	}
	return nil
}

// Lock.

// LockInput contains parameters for locking a Terraform state: the state, and
// the lock info Terraform's HTTP backend writes when it takes a lock.
// lib/api/terraform/state.rb requires all seven keys of the lock info, and
// keeps only the ID: the holder and the time are the token's user and the
// moment GitLab took the lock, and the other four are answered back as sent.
// So the ID is the one a caller must choose, and each of the other six is sent
// empty when the caller leaves it out, which GitLab takes as present.
type LockInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name" jsonschema:"Terraform state name,required"`
	LockID    string               `json:"lock_id" jsonschema:"ID to take the lock under, up to 255 characters, such as a UUID, which is what terraform generates. An unlock that names the lock, and a state write while it is held, pass this ID,required"`
	Operation string               `json:"operation,omitempty" jsonschema:"Terraform operation the lock is taken for, such as OperationTypeApply. GitLab answers it back and does not store it"`
	Info      string               `json:"info,omitempty" jsonschema:"Free text about the lock. GitLab answers it back and does not store it"`
	Who       string               `json:"who,omitempty" jsonschema:"Who takes the lock, as terraform writes it (user@host). GitLab records the token's user as the holder and answers with that username instead"`
	Version   string               `json:"version,omitempty" jsonschema:"Terraform version that takes the lock. GitLab answers it back and does not store it"`
	Created   string               `json:"created,omitempty" jsonschema:"When the lock was created, as terraform writes it. GitLab records the moment it takes the lock and answers with that instead"`
	Path      string               `json:"path,omitempty" jsonschema:"Path of the state the lock covers, as terraform writes it, usually empty. GitLab answers it back and does not store it"`
}

// LockOutput represents the lock GitLab took: the lock info it answered
// with, whose ID, holder and creation time are the ones it recorded.
type LockOutput struct {
	toolutil.HintableOutput
	Success   bool   `json:"success"`
	Message   string `json:"message"`
	LockID    string `json:"lock_id"`
	Who       string `json:"who,omitempty"`
	Created   string `json:"created,omitempty"`
	Operation string `json:"operation,omitempty"`
	Info      string `json:"info,omitempty"`
	Version   string `json:"version,omitempty"`
	Path      string `json:"path,omitempty"`
}

// lockInfo is the lock info of Terraform's HTTP backend, spelled as GitLab's
// lock route reads it from the body and answers it.
type lockInfo struct {
	ID        string `json:"ID"`
	Operation string `json:"Operation"`
	Info      string `json:"Info"`
	Who       string `json:"Who"`
	Version   string `json:"Version"`
	Created   string `json:"Created"`
	Path      string `json:"Path"`
}

// lockOperation labels every error the lock reports.
const lockOperation = "gitlab_lock_terraform_state"

// lockConflictHint is what a caller can do when the state is already locked
// and GitLab's answer names no lock to release.
//
// It and the two hints below are one literal each rather than two joined with
// a plus: a package-level declaration carries no coverage counter, so a
// mutation run files the arithmetic mutant on that plus as not covered, and
// no test can kill it, since subtracting one string from another does not
// compile.
const lockConflictHint = "the state is already locked; release the lock with admin.terraform_state_unlock, passing the lock_id it was taken under, or no lock_id to release it whatever its ID"

// lockHeldHint is lockConflictHint for the lock GitLab's answer names: its
// ID, which an unlock can release it by, its holder and when it was taken.
const lockHeldHint = "the state is already locked under lock ID %q, held by %s since %s; release it with admin.terraform_state_unlock, passing that ID as lock_id, or no lock_id to release it whatever its ID"

// Lock locks a Terraform state with the lock info the caller gives.
//
// TerraformStates.Lock takes no options and sends no body, and GitLab refuses
// a lock without the lock info with 400, so the lock
// info is written into the body through a request option, and the lock GitLab
// answers with, which the method does not decode, is read from the captured
// response (ADR-0021).
func Lock(ctx context.Context, client *gitlabclient.Client, input LockInput) (LockOutput, error) {
	if strings.TrimSpace(input.LockID) == "" {
		return LockOutput{}, toolutil.ErrRequiredString(lockOperation, "lock_id")
	}
	ctx, captured := gitlabclient.WithResponseCapture(ctx)
	_, err := client.GL().TerraformStates.Lock(string(input.ProjectID), input.Name, gl.WithContext(ctx), lockInfoBody(lockInfo{
		ID:        input.LockID,
		Operation: input.Operation,
		Info:      input.Info,
		Who:       input.Who,
		Version:   input.Version,
		Created:   input.Created,
		Path:      input.Path,
	}))
	if err != nil {
		return LockOutput{}, toolutil.WrapErrWithStatusHint(lockOperation, err, http.StatusConflict, conflictHint(captured))
	}
	var lock lockInfo
	if err = captured.Decode(&lock); err != nil {
		return LockOutput{}, toolutil.WrapErr(lockOperation, fmt.Errorf("GitLab accepted the lock, but its answer is not the lock info: %w; read the state with admin.terraform_state_get to see whether it is locked", err))
	}
	return LockOutput{
		Success:   true,
		Message:   fmt.Sprintf("State '%s' locked", input.Name),
		LockID:    lock.ID,
		Who:       lock.Who,
		Created:   lock.Created,
		Operation: lock.Operation,
		Info:      lock.Info,
		Version:   lock.Version,
		Path:      lock.Path,
	}, nil
}

// conflictHint is the hint a refused lock carries when GitLab answered 409:
// lib/api/terraform/state.rb answers it with the lock the state is held
// under, whose ID, holder and time the hint names, so the caller can release
// that lock by its ID rather than whatever lock there is. The answer is read
// from the capture, since the error leaves out a body that is not one of
// GitLab's error messages; an answer that names no lock leaves the hint
// general.
func conflictHint(captured *gitlabclient.ResponseCapture) string {
	var held lockInfo
	if err := captured.Decode(&held); err != nil || held.ID == "" {
		return lockConflictHint
	}
	return fmt.Sprintf(lockHeldHint, held.ID, held.Who, held.Created)
}

// lockInfoBody returns the request option that writes info as the JSON body
// of TerraformStates.Lock, which takes no options and so sends none.
func lockInfoBody(info lockInfo) gl.RequestOptionFunc {
	return func(req *retryablehttp.Request) error {
		body, marshalErr := json.Marshal(info)
		// A struct of strings marshals without error, and SetBody takes a
		// byte slice without one; both are joined rather than branched on so
		// that neither impossible failure is left untested.
		return errors.Join(marshalErr, req.SetBody(body))
	}
}

// Unlock.

// UnlockInput contains parameters for releasing the lock of a Terraform
// state.
type UnlockInput struct {
	ProjectID toolutil.StringOrInt `json:"project_id" jsonschema:"Project ID or URL-encoded path,required"`
	Name      string               `json:"name" jsonschema:"Terraform state name,required"`
	LockID    string               `json:"lock_id,omitempty" jsonschema:"ID the lock was taken under. GitLab releases the lock only when it matches and answers 409 when it does not. Leave it out to release the lock whatever its ID, as terraform force-unlock does"`
}

// UnlockOutput represents the result of releasing a lock. GitLab answers the
// release with no body.
type UnlockOutput struct {
	toolutil.HintableOutput
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// unlockOperation labels every error the unlock reports.
const unlockOperation = "gitlab_unlock_terraform_state"

// unlockConflictHint is what a caller can do when GitLab refuses to release a
// lock taken under another ID.
const unlockConflictHint = "the lock is held under another ID: pass the lock_id it was taken under, or leave lock_id out to release it whatever its ID"

// Unlock releases the lock of a Terraform state, the one taken under the
// caller's lock ID when it gives one and any lock when it does not.
//
// TerraformStates.Unlock takes no options, so the lock ID GitLab matches the
// lock against is written into the query through a request option.
func Unlock(ctx context.Context, client *gitlabclient.Client, input UnlockInput) (UnlockOutput, error) {
	_, err := client.GL().TerraformStates.Unlock(string(input.ProjectID), input.Name, gl.WithContext(ctx), lockIDQuery(input.LockID))
	if err != nil {
		return UnlockOutput{}, toolutil.WrapErrWithStatusHint(unlockOperation, err, http.StatusConflict, unlockConflictHint)
	}
	return UnlockOutput{Success: true, Message: fmt.Sprintf("State '%s' unlocked", input.Name)}, nil
}

// lockIDQuery returns the request option that writes lockID into the query
// of TerraformStates.Unlock, and none for an empty one, which is how GitLab
// is asked to release the lock whatever its ID.
func lockIDQuery(lockID string) gl.RequestOptionFunc {
	if lockID == "" {
		return nil
	}
	return func(req *retryablehttp.Request) error {
		query := req.URL.Query()
		query.Set("ID", lockID)
		req.URL.RawQuery = query.Encode()
		return nil
	}
}

// formatters.
