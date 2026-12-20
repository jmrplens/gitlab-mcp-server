// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package searchadmin

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of advanced search and Knowledge Graph indexing, with the
// migration or the namespace in its segment where one is named.
const (
	migrationsPath   = "admin/search/migrations"
	migrationPath    = "admin/search/migrations/%s"
	rolloutPath      = "elasticsearch_indexed_namespaces/rollout"
	rollbackPath     = "elasticsearch_indexed_namespaces/rollback"
	kgNamespacesPath = "admin/knowledge_graph/namespaces"
	kgNamespacePath  = "admin/knowledge_graph/namespaces/%s"
)

// The operations the actions wrap their errors with.
const (
	opMigrationList  = "gitlab_admin_search_migration_list"
	opMigrationGet   = "gitlab_admin_search_migration_get"
	opRollout        = "gitlab_admin_elasticsearch_namespace_rollout"
	opRollback       = "gitlab_admin_elasticsearch_namespace_rollback"
	opKGList         = "gitlab_admin_knowledge_graph_namespace_list"
	opKGEnable       = "gitlab_admin_knowledge_graph_namespace_enable"
	opKGDisable      = "gitlab_admin_knowledge_graph_namespace_disable"
	paramMigrationID = "migration_id"
	paramPercentage  = "percentage"
	paramPlan        = "plan"
	paramNamespaceID = "namespace_id"
)

// The hints of a refused request. GitLab answers the advanced search
// migrations 400 while Elasticsearch indexing is off, the Knowledge Graph 400
// for a namespace that is not a root one and 403 when the license lacks it,
// and 404 for a migration or namespace it does not find.
const (
	hintBadRequest = "advanced search migrations are served only while Elasticsearch indexing is on (Admin area > Settings > Search), a rollout takes a percentage from 0 to 100 and a paid plan, and the Knowledge Graph indexes root namespaces only; GitLab's answer names which"
	hintNotFound   = "GitLab found no such migration or namespace: list the migrations with admin.search_migration_list, and the Knowledge Graph namespaces with admin.knowledge_graph_namespace_list"
	hintForbidden  = "these routes require administrator access on GitLab Premium or Ultimate, and the Knowledge Graph a license that includes it"
)

// MigrationListInput takes nothing: GitLab answers every migration.
type MigrationListInput struct{}

// MigrationGetInput names one advanced search migration.
type MigrationGetInput struct {
	MigrationID toolutil.StringOrInt `json:"migration_id" jsonschema:"Version (such as 20230427555555) or name (such as BackfillHiddenOnMergeRequests) of the advanced search migration,required"`
}

// RolloutInput is the percentage of a plan's namespaces Elasticsearch
// indexing is rolled out or back to.
type RolloutInput struct {
	Percentage *int64 `json:"percentage" jsonschema:"Percentage of the plan's namespaces, from 0 to 100,required"`
	Plan       string `json:"plan"       jsonschema:"Subscription plan whose namespaces are rolled out or back, such as premium or ultimate,required"`
}

// KGNamespaceListInput takes nothing: GitLab answers the twenty namespaces
// enabled most recently.
type KGNamespaceListInput struct{}

// KGNamespaceInput names the root namespace the Knowledge Graph is enabled
// or disabled for.
type KGNamespaceInput struct {
	NamespaceID toolutil.StringOrInt `json:"namespace_id" jsonschema:"ID or full path of a root namespace (a top-level group),required"`
}

// Migration is one advanced search migration, as
// API::Entities::Search::Migration renders it. Its state is whatever the
// migration stored, which differs from one migration to another.
type Migration struct {
	toolutil.HintableOutput
	Version        int64          `json:"version"`
	Name           string         `json:"name"`
	StartedAt      string         `json:"started_at,omitempty"`
	CompletedAt    string         `json:"completed_at,omitempty"`
	Completed      bool           `json:"completed"`
	Obsolete       bool           `json:"obsolete"`
	MigrationState map[string]any `json:"migration_state,omitempty"`
}

// MigrationListOutput is every advanced search migration GitLab ships,
// answered whole rather than by page.
type MigrationListOutput struct {
	toolutil.HintableOutput
	Migrations []Migration `json:"migrations"`
}

// RolloutOutput is the ID of the background job GitLab queued for a rollout
// or a rollback, left out when GitLab queued none: from 19.7 both routes
// check their parameters, do nothing and answer {}.
type RolloutOutput struct {
	toolutil.HintableOutput
	JobID string `json:"job_id,omitempty"`
}

// KGNamespace is one namespace the Knowledge Graph indexes, as
// API::Entities::Analytics::KnowledgeGraph::EnabledNamespace renders it.
type KGNamespace struct {
	toolutil.HintableOutput
	ID              int64  `json:"id"`
	RootNamespaceID int64  `json:"root_namespace_id"`
	CreatedAt       string `json:"created_at,omitempty"`
}

// KGNamespaceListOutput is the namespaces the Knowledge Graph indexes, the
// twenty enabled most recently at most.
type KGNamespaceListOutput struct {
	toolutil.HintableOutput
	Namespaces []KGNamespace `json:"namespaces"`
}

// ListMigrations lists every advanced search migration, through GET
// /admin/search/migrations.
func ListMigrations(ctx context.Context, client *gitlabclient.Client, _ MigrationListInput) (MigrationListOutput, error) {
	if err := ctx.Err(); err != nil {
		return MigrationListOutput{}, err
	}
	var migrations []Migration
	if err := send(ctx, client, opMigrationList, http.MethodGet, migrationsPath, nil, &migrations); err != nil {
		return MigrationListOutput{}, err
	}
	if migrations == nil {
		migrations = []Migration{}
	}
	return MigrationListOutput{Migrations: migrations}, nil
}

// GetMigration reads one advanced search migration by its version or name,
// through GET /admin/search/migrations/:migration_id.
func GetMigration(ctx context.Context, client *gitlabclient.Client, input MigrationGetInput) (Migration, error) {
	if err := ctx.Err(); err != nil {
		return Migration{}, err
	}
	migration := strings.TrimSpace(input.MigrationID.String())
	if migration == "" {
		return Migration{}, toolutil.ErrRequiredString(opMigrationGet, paramMigrationID)
	}
	if err := toolutil.RejectTraversalArg(opMigrationGet, paramMigrationID, migration); err != nil {
		return Migration{}, err
	}
	var out Migration
	err := send(ctx, client, opMigrationGet, http.MethodGet, fmt.Sprintf(migrationPath, gl.PathEscape(migration)), nil, &out)
	return out, err
}

// RolloutNamespaces queues the rollout of Elasticsearch indexing to a
// percentage of a plan's namespaces, through PUT
// /elasticsearch_indexed_namespaces/rollout. A percentage below the one
// already rolled out changes nothing, and from GitLab 19.7 none does.
func RolloutNamespaces(ctx context.Context, client *gitlabclient.Client, input RolloutInput) (RolloutOutput, error) {
	return queueRollout(ctx, client, opRollout, rolloutPath, input)
}

// RollbackNamespaces queues the rollback of Elasticsearch indexing to a
// percentage of a plan's namespaces, through PUT
// /elasticsearch_indexed_namespaces/rollback, removing the rest from the
// index. A percentage above the one rolled out changes nothing, and from
// GitLab 19.7 none does.
func RollbackNamespaces(ctx context.Context, client *gitlabclient.Client, input RolloutInput) (RolloutOutput, error) {
	return queueRollout(ctx, client, opRollback, rollbackPath, input)
}

// queueRollout sends a rollout or a rollback and publishes the ID of the job
// GitLab queued. The answer is that ID as a bare string until 19.6 and an
// empty object from 19.7, which queues nothing.
func queueRollout(ctx context.Context, client *gitlabclient.Client, op, path string, input RolloutInput) (RolloutOutput, error) {
	if err := requireRollout(ctx, op, input); err != nil {
		return RolloutOutput{}, err
	}
	var answer any
	if err := send(ctx, client, op, http.MethodPut, path, input, &answer); err != nil {
		return RolloutOutput{}, err
	}
	jobID, _ := answer.(string)
	return RolloutOutput{JobID: jobID}, nil
}

// ListKGNamespaces lists the namespaces the Knowledge Graph indexes, the
// twenty enabled most recently at most, through GET
// /admin/knowledge_graph/namespaces.
func ListKGNamespaces(ctx context.Context, client *gitlabclient.Client, _ KGNamespaceListInput) (KGNamespaceListOutput, error) {
	if err := ctx.Err(); err != nil {
		return KGNamespaceListOutput{}, err
	}
	var namespaces []KGNamespace
	if err := send(ctx, client, opKGList, http.MethodGet, kgNamespacesPath, nil, &namespaces); err != nil {
		return KGNamespaceListOutput{}, err
	}
	if namespaces == nil {
		namespaces = []KGNamespace{}
	}
	return KGNamespaceListOutput{Namespaces: namespaces}, nil
}

// EnableKGNamespace enables the Knowledge Graph for a root namespace,
// through PUT /admin/knowledge_graph/namespaces/:id.
func EnableKGNamespace(ctx context.Context, client *gitlabclient.Client, input KGNamespaceInput) (KGNamespace, error) {
	namespace, err := kgNamespace(ctx, opKGEnable, input)
	if err != nil {
		return KGNamespace{}, err
	}
	var out KGNamespace
	err = send(ctx, client, opKGEnable, http.MethodPut, fmt.Sprintf(kgNamespacePath, gl.PathEscape(namespace)), nil, &out)
	return out, err
}

// DisableKGNamespace disables the Knowledge Graph for a root namespace,
// through DELETE /admin/knowledge_graph/namespaces/:id.
func DisableKGNamespace(ctx context.Context, client *gitlabclient.Client, input KGNamespaceInput) error {
	namespace, err := kgNamespace(ctx, opKGDisable, input)
	if err != nil {
		return err
	}
	return send(ctx, client, opKGDisable, http.MethodDelete, fmt.Sprintf(kgNamespacePath, gl.PathEscape(namespace)), nil, nil)
}

// requireRollout refuses, before any request, a call that has ended or does
// not name a percentage from 0 to 100 and a plan.
func requireRollout(ctx context.Context, op string, input RolloutInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.Percentage == nil {
		return fmt.Errorf("%s: %s is required (0 to 100). Ensure you use the exact parameter name '%s' as documented in the tool description", op, paramPercentage, paramPercentage)
	}
	if *input.Percentage < 0 || *input.Percentage > 100 {
		return fmt.Errorf("%s must be from 0 to 100, got %d", paramPercentage, *input.Percentage)
	}
	if strings.TrimSpace(input.Plan) == "" {
		return toolutil.ErrRequiredString(op, paramPlan)
	}
	return nil
}

// kgNamespace returns the root namespace input names, refusing a call that
// has ended, names none or names one with a dot segment.
func kgNamespace(ctx context.Context, op string, input KGNamespaceInput) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	namespace := strings.TrimSpace(input.NamespaceID.String())
	if namespace == "" {
		return "", toolutil.ErrRequiredString(op, paramNamespaceID)
	}
	if err := toolutil.RejectTraversalArg(op, paramNamespaceID, namespace); err != nil {
		return "", err
	}
	return namespace, nil
}

// send sends one request and decodes its answer into out, when out is not
// nil.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, body, out any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		return refusal(op, err)
	}
	return nil
}

// refusal wraps what GitLab refused a request with, adding the way out its
// status names.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintBadRequest)
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintForbidden)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
