// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package dbmigrations

import (
	"context"
	"fmt"
	"net/http"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the batched background migrations
// (lib/api/admin/batched_background_migrations.rb) and operations
// (lib/api/admin/batched_background_operations.rb), with the numeric ID where
// one is named. client-go models none of them, so each request is built here.
const (
	batchedMigrationsPath       = "admin/batched_background_migrations"
	batchedMigrationPath        = "admin/batched_background_migrations/%d"
	batchedMigrationPausePath   = "admin/batched_background_migrations/%d/pause"
	batchedMigrationResumePath  = "admin/batched_background_migrations/%d/resume"
	batchedOperationsPath       = "admin/batched_background_operations"
	batchedOperationPath        = "admin/batched_background_operations/%d"
	batchedOperationStopPath    = "admin/batched_background_operations/%d/stop"
	batchedOperationRestartPath = "admin/batched_background_operations/%d/restart"
)

// The operations the batched migration and operation actions wrap their
// errors with.
const (
	opMigrationList    = "gitlab_admin_batched_background_migration_list"
	opMigrationGet     = "gitlab_admin_batched_background_migration_get"
	opMigrationPause   = "gitlab_admin_batched_background_migration_pause"
	opMigrationResume  = "gitlab_admin_batched_background_migration_resume"
	opOperationList    = "gitlab_admin_batched_background_operation_list"
	opOperationGet     = "gitlab_admin_batched_background_operation_get"
	opOperationStop    = "gitlab_admin_batched_background_operation_stop"
	opOperationRestart = "gitlab_admin_batched_background_operation_restart"
)

// The hints of a 404, and of the 422 GitLab answers a pause, resume, stop or
// restart of a migration or operation in a state that refuses it.
const (
	hintMigrationNotFound  = "GitLab has no batched background migration with that id in that database; list them with admin.batched_background_migration_list"
	hintOperationNotFound  = "GitLab has no batched background operation with that id in that database; pass the trailing number of the id admin.batched_background_operation_list shows (1 for cell_local:1:1)"
	hintMigrationState     = "GitLab pauses only an active migration and resumes only a paused one; read its status with admin.batched_background_migration_get"
	hintOperationStopState = "GitLab stops only a queued, active or paused operation, and restarts only a stopped one; read its status with admin.batched_background_operation_get"
)

// BatchedListInput filters a list of batched background migrations or
// operations. GitLab answers twenty at most, newest first.
type BatchedListInput struct {
	Database     string `json:"database,omitempty"       url:"database,omitempty"       jsonschema:"Database to read, such as main or ci. Defaults to main"`
	JobClassName string `json:"job_class_name,omitempty" url:"job_class_name,omitempty" jsonschema:"Return only those of this job class, such as CopyColumnUsingBackgroundMigrationJob"`
}

// BatchedMigrationInput names one batched background migration.
type BatchedMigrationInput struct {
	ID       int64  `json:"id"                 url:"-"                  jsonschema:"Batched background migration ID, as admin.batched_background_migration_list returns it,required"`
	Database string `json:"database,omitempty" url:"database,omitempty" jsonschema:"Database the migration runs on, such as main or ci. Defaults to main"`
}

// BatchedOperationInput names one batched background operation by its
// numeric ID. The list publishes an operation's ID as GitLab writes it,
// cell_local:<partition>:<id>, while the routes that name one take the
// trailing number alone.
type BatchedOperationInput struct {
	ID       int64  `json:"id"                 url:"-"                  jsonschema:"Batched background operation numeric ID: the trailing number of the id admin.batched_background_operation_list shows, 1 for cell_local:1:1,required"`
	Database string `json:"database,omitempty" url:"database,omitempty" jsonschema:"Database the operation runs on, such as main or ci. Defaults to main"`
}

// BatchedMigration is one batched background migration as API::Entities::
// BatchedBackgroundMigration renders it. Progress is a percentage, and both
// it and the estimate are null for a migration GitLab cannot estimate.
type BatchedMigration struct {
	toolutil.HintableOutput
	ID                     int64    `json:"id"`
	JobClassName           string   `json:"job_class_name"`
	TableName              string   `json:"table_name"`
	ColumnName             string   `json:"column_name"`
	Status                 string   `json:"status"`
	Progress               *float64 `json:"progress,omitempty"`
	CreatedAt              string   `json:"created_at,omitempty"`
	EstimatedTimeRemaining string   `json:"estimated_time_remaining,omitempty"`
}

// BatchedMigrationListOutput is the batched background migrations GitLab
// answered, twenty at most.
type BatchedMigrationListOutput struct {
	toolutil.HintableOutput
	Migrations []BatchedMigration `json:"migrations"`
}

// BatchedOperation is one batched background operation as API::Entities::
// BatchedBackgroundOperation renders it. Its ID is the external one,
// cell_local:<partition>:<id>.
type BatchedOperation struct {
	toolutil.HintableOutput
	ID           string `json:"id"`
	Partition    int64  `json:"partition"`
	JobClassName string `json:"job_class_name"`
	TableName    string `json:"table_name"`
	ColumnName   string `json:"column_name"`
	Status       string `json:"status"`
	CreatedAt    string `json:"created_at,omitempty"`
	StartedAt    string `json:"started_at,omitempty"`
	FinishedAt   string `json:"finished_at,omitempty"`
	OnHoldUntil  string `json:"on_hold_until,omitempty"`
}

// BatchedOperationListOutput is the batched background operations GitLab
// answered, twenty at most.
type BatchedOperationListOutput struct {
	toolutil.HintableOutput
	Operations []BatchedOperation `json:"operations"`
}

// ListBatchedMigrations lists a database's batched background migrations,
// through GET /admin/batched_background_migrations.
func ListBatchedMigrations(ctx context.Context, client *gitlabclient.Client, input BatchedListInput) (BatchedMigrationListOutput, error) {
	if err := ctx.Err(); err != nil {
		return BatchedMigrationListOutput{}, err
	}
	var migrations []BatchedMigration
	if err := send(ctx, client, call{op: opMigrationList, method: http.MethodGet, path: batchedMigrationsPath, opt: input, notFound: hintDatabaseNotFound}, &migrations); err != nil {
		return BatchedMigrationListOutput{}, err
	}
	if migrations == nil {
		migrations = []BatchedMigration{}
	}
	return BatchedMigrationListOutput{Migrations: migrations}, nil
}

// GetBatchedMigration reads one batched background migration, through GET
// /admin/batched_background_migrations/:id.
func GetBatchedMigration(ctx context.Context, client *gitlabclient.Client, input BatchedMigrationInput) (BatchedMigration, error) {
	path := fmt.Sprintf(batchedMigrationPath, input.ID)
	return migrationCall(ctx, client, call{op: opMigrationGet, method: http.MethodGet, path: path}, input)
}

// PauseBatchedMigration pauses an active batched background migration,
// through PUT /admin/batched_background_migrations/:id/pause.
func PauseBatchedMigration(ctx context.Context, client *gitlabclient.Client, input BatchedMigrationInput) (BatchedMigration, error) {
	path := fmt.Sprintf(batchedMigrationPausePath, input.ID)
	return migrationCall(ctx, client, call{op: opMigrationPause, method: http.MethodPut, path: path}, input)
}

// ResumeBatchedMigration resumes a paused batched background migration,
// through PUT /admin/batched_background_migrations/:id/resume.
func ResumeBatchedMigration(ctx context.Context, client *gitlabclient.Client, input BatchedMigrationInput) (BatchedMigration, error) {
	path := fmt.Sprintf(batchedMigrationResumePath, input.ID)
	return migrationCall(ctx, client, call{op: opMigrationResume, method: http.MethodPut, path: path}, input)
}

// migrationCall sends c, a request that names a migration, and decodes the
// migration GitLab answers with.
func migrationCall(ctx context.Context, client *gitlabclient.Client, c call, input BatchedMigrationInput) (BatchedMigration, error) {
	if err := requireID(ctx, c.op, input.ID); err != nil {
		return BatchedMigration{}, err
	}
	c.opt, c.notFound, c.unprocessable = input, hintMigrationNotFound, hintMigrationState
	var migration BatchedMigration
	if err := send(ctx, client, c, &migration); err != nil {
		return BatchedMigration{}, err
	}
	return migration, nil
}

// ListBatchedOperations lists a database's batched background operations,
// through GET /admin/batched_background_operations.
func ListBatchedOperations(ctx context.Context, client *gitlabclient.Client, input BatchedListInput) (BatchedOperationListOutput, error) {
	if err := ctx.Err(); err != nil {
		return BatchedOperationListOutput{}, err
	}
	var operations []BatchedOperation
	if err := send(ctx, client, call{op: opOperationList, method: http.MethodGet, path: batchedOperationsPath, opt: input, notFound: hintDatabaseNotFound}, &operations); err != nil {
		return BatchedOperationListOutput{}, err
	}
	if operations == nil {
		operations = []BatchedOperation{}
	}
	return BatchedOperationListOutput{Operations: operations}, nil
}

// GetBatchedOperation reads one batched background operation, through GET
// /admin/batched_background_operations/:id.
func GetBatchedOperation(ctx context.Context, client *gitlabclient.Client, input BatchedOperationInput) (BatchedOperation, error) {
	path := fmt.Sprintf(batchedOperationPath, input.ID)
	return operationCall(ctx, client, call{op: opOperationGet, method: http.MethodGet, path: path}, input)
}

// StopBatchedOperation stops a queued, active or paused batched background
// operation, through PUT /admin/batched_background_operations/:id/stop.
func StopBatchedOperation(ctx context.Context, client *gitlabclient.Client, input BatchedOperationInput) (BatchedOperation, error) {
	path := fmt.Sprintf(batchedOperationStopPath, input.ID)
	return operationCall(ctx, client, call{op: opOperationStop, method: http.MethodPut, path: path}, input)
}

// RestartBatchedOperation restarts a stopped batched background operation,
// through PUT /admin/batched_background_operations/:id/restart.
func RestartBatchedOperation(ctx context.Context, client *gitlabclient.Client, input BatchedOperationInput) (BatchedOperation, error) {
	path := fmt.Sprintf(batchedOperationRestartPath, input.ID)
	return operationCall(ctx, client, call{op: opOperationRestart, method: http.MethodPut, path: path}, input)
}

// operationCall sends c, a request that names an operation, and decodes the
// operation GitLab answers with.
func operationCall(ctx context.Context, client *gitlabclient.Client, c call, input BatchedOperationInput) (BatchedOperation, error) {
	if err := requireID(ctx, c.op, input.ID); err != nil {
		return BatchedOperation{}, err
	}
	c.opt, c.notFound, c.unprocessable = input, hintOperationNotFound, hintOperationStopState
	var operation BatchedOperation
	if err := send(ctx, client, c, &operation); err != nil {
		return BatchedOperation{}, err
	}
	return operation, nil
}

// requireID refuses, before any request, a call that has ended or names no
// migration or operation.
func requireID(ctx context.Context, op string, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if id <= 0 {
		return toolutil.ErrRequiredInt64(op, "id")
	}
	return nil
}
