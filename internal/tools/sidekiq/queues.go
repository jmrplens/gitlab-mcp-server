// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package sidekiq

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// queueJobsPath is DELETE /admin/sidekiq/queues/:queue_name, with the
// escaped queue name in its last segment. client-go has no method for it, so
// the request is built here.
const queueJobsPath = "admin/sidekiq/queues/%s"

// opQueueDelete labels every error the queue delete reports.
const opQueueDelete = "gitlab_admin_sidekiq_queue_delete"

// errNoMetadata refuses a queue delete that names no metadata key, which
// GitLab would refuse with 400 rather than delete every job of the queue.
var errNoMetadata = errors.New("no metadata key given")

// The hints of a refused queue delete: GitLab answers 400 when no metadata is
// given and 404 for a queue it does not know.
const (
	hintQueueMetadata = "pass at least one metadata key the jobs to delete were scheduled with, such as user, project or worker_class"
	hintQueueNotFound = "GitLab knows no Sidekiq queue by that name; admin.sidekiq_queue_metrics lists the queues"
)

// QueueMetadata is the application context a Sidekiq job is scheduled with
// (Gitlab::SidekiqQueue::ALLOWED_KEYS): a job is deleted when every key given
// matches its own. GitLab requires at least one.
type QueueMetadata struct {
	User                         string `json:"user,omitempty"                            url:"user,omitempty"                            jsonschema:"Username of the user who scheduled the jobs"`
	UserID                       string `json:"user_id,omitempty"                         url:"user_id,omitempty"                         jsonschema:"ID of the user who scheduled the jobs"`
	ScopedUser                   string `json:"scoped_user,omitempty"                     url:"scoped_user,omitempty"                     jsonschema:"Username of the user the jobs act for"`
	ScopedUserID                 string `json:"scoped_user_id,omitempty"                  url:"scoped_user_id,omitempty"                  jsonschema:"ID of the user the jobs act for"`
	Project                      string `json:"project,omitempty"                         url:"project,omitempty"                         jsonschema:"Full path of the project the jobs were scheduled from"`
	RootNamespace                string `json:"root_namespace,omitempty"                  url:"root_namespace,omitempty"                  jsonschema:"Root namespace of the project"`
	GlRootNamespaceID            string `json:"gl_root_namespace_id,omitempty"            url:"gl_root_namespace_id,omitempty"            jsonschema:"ID of the root namespace"`
	GlUserID                     string `json:"gl_user_id,omitempty"                      url:"gl_user_id,omitempty"                      jsonschema:"ID of the GitLab user in the job's context"`
	OrganizationID               string `json:"organization_id,omitempty"                 url:"organization_id,omitempty"                 jsonschema:"ID of the organization"`
	SubscriptionPlan             string `json:"subscription_plan,omitempty"               url:"subscription_plan,omitempty"               build:"gitlab.com" jsonschema:"Subscription plan of the root namespace, GitLab.com only"`
	CallerID                     string `json:"caller_id,omitempty"                       url:"caller_id,omitempty"                       jsonschema:"Endpoint or background job that scheduled the jobs, such as ProjectsController#create or PostReceive"`
	RootCallerID                 string `json:"root_caller_id,omitempty"                  url:"root_caller_id,omitempty"                  jsonschema:"Endpoint or background job at the root of the chain that scheduled the jobs"`
	FeatureCategory              string `json:"feature_category,omitempty"                url:"feature_category,omitempty"                jsonschema:"Feature category of the jobs, such as team_planning or code_review"`
	WorkerClass                  string `json:"worker_class,omitempty"                    url:"worker_class,omitempty"                    jsonschema:"Class of the jobs' worker, such as PostReceive or MergeWorker"`
	RelatedClass                 string `json:"related_class,omitempty"                   url:"related_class,omitempty"                   jsonschema:"Class related to the jobs"`
	ClientID                     string `json:"client_id,omitempty"                       url:"client_id,omitempty"                       jsonschema:"ID of the client whose request scheduled the jobs"`
	ClientName                   string `json:"client_name,omitempty"                     url:"client_name,omitempty"                     jsonschema:"Client whose request scheduled the jobs, such as vscode"`
	ClientType                   string `json:"client_type,omitempty"                     url:"client_type,omitempty"                     jsonschema:"Kind of client whose request scheduled the jobs, such as browser, ide or mobile"`
	ClientVersion                string `json:"client_version,omitempty"                  url:"client_version,omitempty"                  jsonschema:"Release of the client whose request scheduled the jobs"`
	RemoteIP                     string `json:"remote_ip,omitempty"                       url:"remote_ip,omitempty"                       jsonschema:"Address of the request that scheduled the jobs"`
	JobID                        string `json:"job_id,omitempty"                          url:"job_id,omitempty"                          jsonschema:"ID of the CI job in the jobs' context"`
	PipelineID                   string `json:"pipeline_id,omitempty"                     url:"pipeline_id,omitempty"                     jsonschema:"ID of the CI pipeline in the jobs' context"`
	MergeActionStatus            string `json:"merge_action_status,omitempty"             url:"merge_action_status,omitempty"             jsonschema:"Merge action status in the jobs' context"`
	BulkImportEntityID           string `json:"bulk_import_entity_id,omitempty"           url:"bulk_import_entity_id,omitempty"           jsonschema:"ID of the bulk import entity in the jobs' context"`
	KubernetesAgentID            string `json:"kubernetes_agent_id,omitempty"             url:"kubernetes_agent_id,omitempty"             jsonschema:"ID of the agent for Kubernetes in the jobs' context"`
	AIResource                   string `json:"ai_resource,omitempty"                     url:"ai_resource,omitempty"                     build:"ee" jsonschema:"AI resource in the jobs' context. Needs GitLab Enterprise Edition"`
	ArtifactSize                 string `json:"artifact_size,omitempty"                   url:"artifact_size,omitempty"                   jsonschema:"Artifact size in the jobs' context"`
	ArtifactUsedCDN              string `json:"artifact_used_cdn,omitempty"               url:"artifact_used_cdn,omitempty"               jsonschema:"Whether the artifact was served from a CDN, in the jobs' context"`
	ArtifactsDependenciesCount   string `json:"artifacts_dependencies_count,omitempty"    url:"artifacts_dependencies_count,omitempty"    jsonschema:"Number of artifact dependencies in the jobs' context"`
	ArtifactsDependenciesSize    string `json:"artifacts_dependencies_size,omitempty"     url:"artifacts_dependencies_size,omitempty"     jsonschema:"Size of the artifact dependencies in the jobs' context"`
	MvccManifest                 string `json:"mvcc_manifest,omitempty"                   url:"mvcc_manifest,omitempty"                   jsonschema:"MVCC manifest in the jobs' context"`
	SidekiqDestinationShardRedis string `json:"sidekiq_destination_shard_redis,omitempty" url:"sidekiq_destination_shard_redis,omitempty" jsonschema:"Redis shard the jobs were routed to"`
}

// hasKey reports whether at least one metadata key is set.
func (m QueueMetadata) hasKey() bool {
	for _, field := range reflect.ValueOf(m).Fields() {
		if strings.TrimSpace(field.String()) != "" {
			return true
		}
	}
	return false
}

// QueueDeleteInput names a queue and the metadata of the jobs to delete.
type QueueDeleteInput struct {
	QueueName string `json:"queue_name" url:"-" jsonschema:"Name of the Sidekiq queue to delete jobs from, such as default or mailers,required"`
	QueueMetadata
}

// QueueDeleteOutput is what one delete did: GitLab gives it thirty seconds,
// and a queue it could not finish in that time answers completed false, which
// the same call repeated continues.
type QueueDeleteOutput struct {
	toolutil.HintableOutput
	DeletedJobs int64 `json:"deleted_jobs"`
	QueueSize   int64 `json:"queue_size"`
	Completed   bool  `json:"completed"`
}

// DeleteQueueJobs deletes the jobs of a Sidekiq queue whose metadata matches
// every key given, through DELETE /admin/sidekiq/queues/:queue_name.
func DeleteQueueJobs(ctx context.Context, client *gitlabclient.Client, input QueueDeleteInput) (QueueDeleteOutput, error) {
	if err := ctx.Err(); err != nil {
		return QueueDeleteOutput{}, err
	}
	if strings.TrimSpace(input.QueueName) == "" {
		return QueueDeleteOutput{}, toolutil.ErrRequiredString(opQueueDelete, "queue_name")
	}
	if !input.hasKey() {
		return QueueDeleteOutput{}, toolutil.WrapErrWithHint(opQueueDelete, errNoMetadata, hintQueueMetadata)
	}
	path := fmt.Sprintf(queueJobsPath, url.PathEscape(input.QueueName))
	req, err := client.GL().NewRequest(http.MethodDelete, path, input.QueueMetadata, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return QueueDeleteOutput{}, toolutil.WrapErr(opQueueDelete, err)
	}
	var out QueueDeleteOutput
	if _, err = client.GL().Do(req, &out); err != nil {
		switch {
		case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
			return QueueDeleteOutput{}, toolutil.WrapErrWithHint(opQueueDelete, err, hintQueueMetadata)
		case toolutil.IsPermissionRefusal(err):
			return QueueDeleteOutput{}, toolutil.WrapErrWithHint(opQueueDelete, err, hintSidekiqAdminRequired)
		default:
			return QueueDeleteOutput{}, toolutil.WrapErrWithStatusHint(opQueueDelete, err, http.StatusNotFound, hintQueueNotFound)
		}
	}
	return out, nil
}
