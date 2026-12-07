// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package activecontext

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the ActiveContext API, with the escaped collection in its
// segment where one is named. client-go models none of them.
const (
	connectionsPath       = "admin/active_context/connections"
	activatePath          = "admin/active_context/connections/activate"
	deactivatePath        = "admin/active_context/connections/deactivate"
	collectionPath        = "admin/active_context/collections/%s"
	enabledNamespacesPath = "admin/active_context/code/enabled_namespaces"
	deadQueuePath         = "admin/active_context/dead_queue"
	deadQueueReplayPath   = "admin/active_context/dead_queue/replay"
)

// The operations the ActiveContext actions wrap their errors with.
const (
	opConnectionList       = "gitlab_admin_active_context_connection_list"
	opConnectionActivate   = "gitlab_admin_active_context_connection_activate"
	opConnectionDeactivate = "gitlab_admin_active_context_connection_deactivate"
	opCollectionUpdate     = "gitlab_admin_active_context_collection_update"
	opNamespaceUpdate      = "gitlab_admin_active_context_namespace_update"
	opDeadQueueClear       = "gitlab_admin_active_context_dead_queue_clear"
	opDeadQueueReplay      = "gitlab_admin_active_context_dead_queue_replay"
)

// The parameters the actions refuse a call without.
const (
	paramConnectionID = "connection_id"
	paramCollectionID = "collection_id"
	paramNamespaceID  = "namespace_id"
	paramState        = "state"
	paramQueue        = "queue"
)

// The hints of a refused ActiveContext request. GitLab answers 404 naming the
// connection when none matches (or, for a call that names none, when no
// connection is active), and names the collection or the enabled namespace
// when the connection holds no such record; a replay's 400 lists the queues
// it can target; 422 says why a collection's shard count cannot change.
const (
	hintNotFound     = "GitLab found no such ActiveContext connection, collection or enabled namespace: list the connections with admin.active_context_connection_list, and leave connection_id out to use the active one, which exists only once an administrator has configured a vector store for semantic code search"
	hintReplayQueues = "GitLab's answer lists the queues a replay may target, such as retry_queue, second_retry_queue, code or code_backfill"
	hintAdmin        = "the ActiveContext API requires administrator access"
)

// namespaceStates is the indexing states GitLab moves an enabled namespace
// to: the values: list of PUT /admin/active_context/code/enabled_namespaces
// (ee/lib/api/admin/ai/active_context.rb).
var namespaceStates = []string{"pending", "ready"}

// ConnectionListInput takes nothing: GitLab answers every connection.
type ConnectionListInput struct{}

// ConnectionActivateInput names the connection to make the active one.
type ConnectionActivateInput struct {
	ConnectionID int64 `json:"connection_id" jsonschema:"ID of the connection to activate. GitLab deactivates the connection active before it, which drops that connection's indexed data and deletes it,required"`
}

// ConnectionDeactivateInput names the connection to deactivate, the active
// one when it names none.
type ConnectionDeactivateInput struct {
	ConnectionID int64 `json:"connection_id,omitempty" jsonschema:"ID of the connection to deactivate. Defaults to the active connection"`
}

// CollectionUpdateInput names a collection and the queue options to change.
type CollectionUpdateInput struct {
	CollectionID    toolutil.StringOrInt `json:"collection_id"               jsonschema:"Name or numeric ID of the collection,required"`
	QueueShardCount *int64               `json:"queue_shard_count,omitempty" jsonschema:"Number of queue shards the collection's items are spread over"`
	QueueShardLimit *int64               `json:"queue_shard_limit,omitempty" jsonschema:"Most queued items processed from each queue shard at a time"`
	ConnectionID    int64                `json:"connection_id,omitempty"     jsonschema:"ID of the connection the collection belongs to. Defaults to the active connection"`
}

// collectionBody is the body of a collection's update: the path carries the
// collection.
type collectionBody struct {
	QueueShardCount *int64 `json:"queue_shard_count,omitempty"`
	QueueShardLimit *int64 `json:"queue_shard_limit,omitempty"`
	ConnectionID    int64  `json:"connection_id,omitempty"`
}

// NamespaceUpdateInput names an enabled namespace and the indexing state to
// move it to.
type NamespaceUpdateInput struct {
	NamespaceID  toolutil.StringOrInt `json:"namespace_id"            jsonschema:"ID or full path of the namespace enabled for semantic code search,required"`
	State        string               `json:"state"                   jsonschema:"Indexing state to move the enabled namespace to: pending, to index it again, or ready,required"`
	ConnectionID int64                `json:"connection_id,omitempty" jsonschema:"ID of the connection the namespace is enabled on. Defaults to the active connection"`
}

// DeadQueueClearInput takes nothing: GitLab clears the whole dead queue.
type DeadQueueClearInput struct{}

// DeadQueueReplayInput names the queue the dead queue's items go back to.
type DeadQueueReplayInput struct {
	Queue string `json:"queue" jsonschema:"Name of the queue the dead items are replayed into, such as retry_queue, second_retry_queue, code or code_backfill,required"`
}

// Connection is one ActiveContext connection, the vector store an index is
// written to, as API::Entities::Ai::ActiveContext::Connection renders it.
type Connection struct {
	toolutil.HintableOutput
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	AdapterClass string `json:"adapter_class"`
	Prefix       string `json:"prefix"`
	Active       bool   `json:"active"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// ConnectionListOutput is every ActiveContext connection of the instance,
// answered whole rather than by page.
type ConnectionListOutput struct {
	toolutil.HintableOutput
	Connections []Connection `json:"connections"`
}

// Collection is one ActiveContext collection, the index of one kind of
// content, as API::Entities::Ai::ActiveContext::Collection renders it.
type Collection struct {
	toolutil.HintableOutput
	ID           int64          `json:"id"`
	Name         string         `json:"name"`
	ConnectionID int64          `json:"connection_id"`
	Options      map[string]any `json:"options,omitempty"`
	CreatedAt    string         `json:"created_at,omitempty"`
	UpdatedAt    string         `json:"updated_at,omitempty"`
}

// EnabledNamespace is one namespace enabled for semantic code search, as
// API::Entities::Ai::ActiveContext::Code::EnabledNamespace renders it.
type EnabledNamespace struct {
	toolutil.HintableOutput
	ID           int64  `json:"id"`
	NamespaceID  int64  `json:"namespace_id"`
	ConnectionID int64  `json:"connection_id"`
	State        string `json:"state"`
	CreatedAt    string `json:"created_at,omitempty"`
	UpdatedAt    string `json:"updated_at,omitempty"`
}

// DeadQueueClearOutput is how many items GitLab cleared from the dead queue.
type DeadQueueClearOutput struct {
	toolutil.HintableOutput
	Cleared int64 `json:"cleared"`
}

// DeadQueueReplayOutput is GitLab's answer to a replay: whether it enqueued
// the background task that replays the dead items, and the task's ID when it
// did. Nothing is enqueued when the dead queue holds nothing.
type DeadQueueReplayOutput struct {
	toolutil.HintableOutput
	Enqueued bool   `json:"enqueued"`
	Queue    string `json:"queue"`
	TaskID   int64  `json:"task_id,omitempty"`
}

// ListConnections lists every ActiveContext connection, through GET
// /admin/active_context/connections.
func ListConnections(ctx context.Context, client *gitlabclient.Client, _ ConnectionListInput) (ConnectionListOutput, error) {
	if err := ctx.Err(); err != nil {
		return ConnectionListOutput{}, err
	}
	var connections []Connection
	if err := send(ctx, client, opConnectionList, http.MethodGet, connectionsPath, nil, &connections); err != nil {
		return ConnectionListOutput{}, err
	}
	if connections == nil {
		connections = []Connection{}
	}
	return ConnectionListOutput{Connections: connections}, nil
}

// ActivateConnection makes a connection the active one, deactivating the one
// active before it, through PUT /admin/active_context/connections/activate.
func ActivateConnection(ctx context.Context, client *gitlabclient.Client, input ConnectionActivateInput) (Connection, error) {
	if err := ctx.Err(); err != nil {
		return Connection{}, err
	}
	if input.ConnectionID <= 0 {
		return Connection{}, toolutil.ErrRequiredInt64(opConnectionActivate, paramConnectionID)
	}
	var out Connection
	err := send(ctx, client, opConnectionActivate, http.MethodPut, activatePath, input, &out)
	return out, err
}

// DeactivateConnection deactivates a connection, the active one when the
// input names none, through PUT /admin/active_context/connections/deactivate.
// GitLab then drops the connection's indexed data and deletes the connection
// in the background.
func DeactivateConnection(ctx context.Context, client *gitlabclient.Client, input ConnectionDeactivateInput) (Connection, error) {
	if err := ctx.Err(); err != nil {
		return Connection{}, err
	}
	if input.ConnectionID < 0 {
		return Connection{}, errOptionalID(opConnectionDeactivate, paramConnectionID)
	}
	var out Connection
	err := send(ctx, client, opConnectionDeactivate, http.MethodPut, deactivatePath, input, &out)
	return out, err
}

// UpdateCollection changes a collection's queue shard count, its queue shard
// limit or both, through PUT /admin/active_context/collections/:id.
func UpdateCollection(ctx context.Context, client *gitlabclient.Client, input CollectionUpdateInput) (Collection, error) {
	if err := ctx.Err(); err != nil {
		return Collection{}, err
	}
	collection := strings.TrimSpace(input.CollectionID.String())
	if collection == "" {
		return Collection{}, toolutil.ErrRequiredString(opCollectionUpdate, paramCollectionID)
	}
	if err := toolutil.RejectTraversalArg(opCollectionUpdate, paramCollectionID, collection); err != nil {
		return Collection{}, err
	}
	if input.QueueShardCount == nil && input.QueueShardLimit == nil {
		return Collection{}, errors.New("set queue_shard_count, queue_shard_limit or both: GitLab refuses a collection update that changes neither")
	}
	if input.ConnectionID < 0 {
		return Collection{}, errOptionalID(opCollectionUpdate, paramConnectionID)
	}
	path := fmt.Sprintf(collectionPath, gl.PathEscape(collection))
	body := collectionBody{QueueShardCount: input.QueueShardCount, QueueShardLimit: input.QueueShardLimit, ConnectionID: input.ConnectionID}
	var out Collection
	err := send(ctx, client, opCollectionUpdate, http.MethodPut, path, body, &out)
	return out, err
}

// UpdateNamespace moves a namespace enabled for semantic code search to the
// pending or the ready indexing state, through PUT
// /admin/active_context/code/enabled_namespaces.
func UpdateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceUpdateInput) (EnabledNamespace, error) {
	if err := ctx.Err(); err != nil {
		return EnabledNamespace{}, err
	}
	if strings.TrimSpace(input.NamespaceID.String()) == "" {
		return EnabledNamespace{}, toolutil.ErrRequiredString(opNamespaceUpdate, paramNamespaceID)
	}
	if strings.TrimSpace(input.State) == "" {
		return EnabledNamespace{}, toolutil.ErrRequiredString(opNamespaceUpdate, paramState)
	}
	if !slices.Contains(namespaceStates, input.State) {
		return EnabledNamespace{}, toolutil.ErrInvalidEnum(paramState, input.State, namespaceStates)
	}
	if input.ConnectionID < 0 {
		return EnabledNamespace{}, errOptionalID(opNamespaceUpdate, paramConnectionID)
	}
	var out EnabledNamespace
	err := send(ctx, client, opNamespaceUpdate, http.MethodPut, enabledNamespacesPath, input, &out)
	return out, err
}

// ClearDeadQueue removes every item from the dead queue, through DELETE
// /admin/active_context/dead_queue, and publishes how many it removed.
func ClearDeadQueue(ctx context.Context, client *gitlabclient.Client, _ DeadQueueClearInput) (DeadQueueClearOutput, error) {
	if err := ctx.Err(); err != nil {
		return DeadQueueClearOutput{}, err
	}
	var out DeadQueueClearOutput
	err := send(ctx, client, opDeadQueueClear, http.MethodDelete, deadQueuePath, nil, &out)
	return out, err
}

// ReplayDeadQueue enqueues the background task that moves the dead queue's
// items into another queue, through POST
// /admin/active_context/dead_queue/replay, on the active connection.
func ReplayDeadQueue(ctx context.Context, client *gitlabclient.Client, input DeadQueueReplayInput) (DeadQueueReplayOutput, error) {
	if err := ctx.Err(); err != nil {
		return DeadQueueReplayOutput{}, err
	}
	if strings.TrimSpace(input.Queue) == "" {
		return DeadQueueReplayOutput{}, toolutil.ErrRequiredString(opDeadQueueReplay, paramQueue)
	}
	var out DeadQueueReplayOutput
	err := send(ctx, client, opDeadQueueReplay, http.MethodPost, deadQueueReplayPath, input, &out)
	return out, err
}

// send sends one ActiveContext request and decodes its answer into out.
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

// errOptionalID refuses a negative value of an optional ID, which a caller
// either gives as a positive ID or leaves out.
func errOptionalID(op, field string) error {
	return fmt.Errorf("%s: %s must be a positive ID or left out", op, field)
}

// refusal wraps what GitLab refused a request with, adding the way out its
// status names. Only a replay's 400 is about its queue; any other 400 is
// GitLab naming the parameter it refused, which its message carries.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintNotFound)
	case op == opDeadQueueReplay && toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintReplayQueues)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintAdmin)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
