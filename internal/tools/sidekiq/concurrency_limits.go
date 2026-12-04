// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sidekiq

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// concurrencyLimitPath is GET, PUT and DELETE
// /admin/sidekiq/concurrency_limits/:worker_class, which GitLab 19.6 added,
// with the escaped worker class in its last segment; a namespaced class keeps
// its :: separator. client-go has none of the three, so each request is built
// here.
const concurrencyLimitPath = "admin/sidekiq/concurrency_limits/%s"

// The operations the concurrency limit actions wrap their errors with.
const (
	opConcurrencyGet    = "gitlab_admin_sidekiq_concurrency_limit_get"
	opConcurrencySet    = "gitlab_admin_sidekiq_concurrency_limit_set"
	opConcurrencyDelete = "gitlab_admin_sidekiq_concurrency_limit_delete"
)

// The hints of a refused concurrency limit action.
const (
	hintWorkerNotFound  = "GitLab knows no Sidekiq worker class by that name; pass the registered class name, such as AuthorizedProjectsWorker or Ci::BuildFinishedWorker"
	hintOverrideRefused = "GitLab refuses an override for a paused worker, while the sidekiq_concurrency_limit_middleware flag is off or the worker's bypass flag is on, and for ConcurrencyLimit::ResumeWorker; limit must be positive and ttl at most the maximum override lifetime"
	paramWorkerClass    = "worker_class"
)

// WorkerClassInput names a registered Sidekiq worker class.
type WorkerClassInput struct {
	WorkerClass string `json:"worker_class" jsonschema:"Registered Sidekiq worker class name, such as AuthorizedProjectsWorker. A namespaced class keeps its :: separator,required"`
}

// ConcurrencyLimitSetInput is an override of a worker's concurrency limit.
type ConcurrencyLimitSetInput struct {
	WorkerClass string `json:"worker_class"  jsonschema:"Registered Sidekiq worker class name, such as AuthorizedProjectsWorker. A namespaced class keeps its :: separator,required"`
	Limit       int64  `json:"limit"         jsonschema:"Positive number of the worker's jobs that may run at once while the override lasts,required"`
	TTL         int64  `json:"ttl,omitempty" jsonschema:"Seconds the override lasts before the adaptive or default limit applies again. Defaults to 1800"`
}

// ConcurrencyLimitOutput is a worker's concurrency limit status as API::
// Entities::SidekiqConcurrencyLimit renders it. The limits and counts are
// null where GitLab has none to report, an override's two fields among them
// while no override is set.
type ConcurrencyLimitOutput struct {
	toolutil.HintableOutput
	WorkerClass                      string `json:"worker_class"`
	ClassLimit                       *int64 `json:"class_limit,omitempty"`
	EffectiveLimit                   *int64 `json:"effective_limit,omitempty"`
	AdaptiveLimit                    *int64 `json:"adaptive_limit,omitempty"`
	DefaultLimitRequiresShardContext bool   `json:"default_limit_requires_shard_context"`
	MiddlewareEnabled                bool   `json:"middleware_enabled"`
	DisabledForWorker                bool   `json:"disabled_for_worker"`
	OverrideLimit                    *int64 `json:"override_limit,omitempty"`
	OverrideTTL                      *int64 `json:"override_ttl,omitempty"`
	RunningJobs                      *int64 `json:"running_jobs,omitempty"`
	DeferredJobs                     *int64 `json:"deferred_jobs,omitempty"`
}

// GetConcurrencyLimit reads a worker's concurrency limit, through GET
// /admin/sidekiq/concurrency_limits/:worker_class.
func GetConcurrencyLimit(ctx context.Context, client *gitlabclient.Client, input WorkerClassInput) (ConcurrencyLimitOutput, error) {
	if err := requireWorker(ctx, opConcurrencyGet, input.WorkerClass); err != nil {
		return ConcurrencyLimitOutput{}, err
	}
	path := fmt.Sprintf(concurrencyLimitPath, url.PathEscape(input.WorkerClass))
	return sendConcurrency(ctx, client, opConcurrencyGet, http.MethodGet, path, nil)
}

// SetConcurrencyLimit sets or replaces a temporary override of a worker's
// concurrency limit, through PUT /admin/sidekiq/concurrency_limits/:worker_class.
// Replacing an override restarts its lifetime; lowering a limit stops no job
// already running.
func SetConcurrencyLimit(ctx context.Context, client *gitlabclient.Client, input ConcurrencyLimitSetInput) (ConcurrencyLimitOutput, error) {
	if err := requireWorker(ctx, opConcurrencySet, input.WorkerClass); err != nil {
		return ConcurrencyLimitOutput{}, err
	}
	if input.Limit <= 0 {
		return ConcurrencyLimitOutput{}, toolutil.ErrRequiredInt64(opConcurrencySet, "limit")
	}
	path := fmt.Sprintf(concurrencyLimitPath, url.PathEscape(input.WorkerClass))
	return sendConcurrency(ctx, client, opConcurrencySet, http.MethodPut, path, overrideBody{Limit: input.Limit, TTL: input.TTL})
}

// overrideBody is the body of an override, its lifetime left out when the
// caller gave none so GitLab applies its default.
type overrideBody struct {
	Limit int64 `json:"limit"`
	TTL   int64 `json:"ttl,omitempty"`
}

// DeleteConcurrencyLimit clears the override of a worker's concurrency limit,
// so its adaptive limit, or else its default, applies again, through DELETE
// /admin/sidekiq/concurrency_limits/:worker_class.
func DeleteConcurrencyLimit(ctx context.Context, client *gitlabclient.Client, input WorkerClassInput) (ConcurrencyLimitOutput, error) {
	if err := requireWorker(ctx, opConcurrencyDelete, input.WorkerClass); err != nil {
		return ConcurrencyLimitOutput{}, err
	}
	path := fmt.Sprintf(concurrencyLimitPath, url.PathEscape(input.WorkerClass))
	return sendConcurrency(ctx, client, opConcurrencyDelete, http.MethodDelete, path, nil)
}

// requireWorker refuses, before any request, a call that has ended or names
// no worker class.
func requireWorker(ctx context.Context, op, workerClass string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(workerClass) == "" {
		return toolutil.ErrRequiredString(op, paramWorkerClass)
	}
	return nil
}

// sendConcurrency sends one concurrency limit request, with body as the
// body of a PUT, and decodes the status GitLab answers every one of them
// with.
func sendConcurrency(ctx context.Context, client *gitlabclient.Client, op, method, path string, body any) (ConcurrencyLimitOutput, error) {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ConcurrencyLimitOutput{}, toolutil.WrapErr(op, err)
	}
	var out ConcurrencyLimitOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusNotFound):
			return ConcurrencyLimitOutput{}, toolutil.WrapErrWithHint(op, err, hintWorkerNotFound)
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return ConcurrencyLimitOutput{}, toolutil.WrapErrWithHint(op, err, hintOverrideRefused)
		case toolutil.IsPermissionRefusal(err):
			return ConcurrencyLimitOutput{}, toolutil.WrapErrWithHint(op, err, hintSidekiqAdminRequired)
		default:
			return ConcurrencyLimitOutput{}, toolutil.WrapErrWithMessage(op, err)
		}
	}
	return out, nil
}
