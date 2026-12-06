// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package zoekt

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the Zoekt API, with the node, the namespace and the project
// in their segments where one is named. GitLab names a node "shard" in them.
const (
	nodesPath            = "admin/zoekt/shards"
	nodeNamespacesPath   = "admin/zoekt/shards/%d/indexed_namespaces"
	nodeNamespacePath    = "admin/zoekt/shards/%d/indexed_namespaces/%d"
	enabledNamespacePath = "admin/zoekt/namespaces/%s"
	projectIndexPath     = "admin/zoekt/projects/%d/index"
)

// The operations the Zoekt actions wrap their errors with.
const (
	opNodeList            = "gitlab_admin_zoekt_node_list"
	opNodeNamespaceList   = "gitlab_admin_zoekt_node_namespace_list"
	opNodeNamespaceAssign = "gitlab_admin_zoekt_node_namespace_assign"
	opNodeNamespaceRemove = "gitlab_admin_zoekt_node_namespace_remove"
	opNamespaceUpdate     = "gitlab_admin_zoekt_namespace_update"
	opProjectIndex        = "gitlab_admin_zoekt_project_index"
)

// The parameters the actions refuse a call without.
const (
	paramNodeID      = "node_id"
	paramNamespaceID = "namespace_id"
	paramProjectID   = "project_id"
	paramReplicas    = "number_of_replicas_override"
)

// The hints of a refused Zoekt request. GitLab answers 400 naming the
// zoekt_indexing_enabled application setting while it is off, and a 400
// naming the record when an override is refused; 404 for a node, namespace,
// project or enabled namespace it does not find.
const (
	hintBadRequest = "GitLab serves these writes only while the zoekt_indexing_enabled application setting is on (Admin area > Settings > Search > Exact code search); otherwise its answer names what it refused"
	hintNotFound   = "GitLab found no such Zoekt node, namespace, project or enabled namespace: list the nodes with admin.zoekt_node_list, and a namespace's override exists only once the namespace is enabled for exact code search"
	hintAdmin      = "the Zoekt API requires administrator access on GitLab Premium or Ultimate"
)

// NodeListInput takes nothing: GitLab answers every node.
type NodeListInput struct{}

// NodeNamespaceListInput names the node whose namespaces are listed.
type NodeNamespaceListInput struct {
	NodeID int64 `json:"node_id" jsonschema:"ID of the Zoekt node, from admin.zoekt_node_list,required"`
}

// NodeNamespaceAssignInput names a node and the namespace it indexes from then
// on. NodeID is a pointer because 0 is a value GitLab acts on, so a call that
// leaves the node out must be told apart from one that names 0.
type NodeNamespaceAssignInput struct {
	NodeID      *int64 `json:"node_id"          jsonschema:"ID of the Zoekt node, from admin.zoekt_node_list, or 0 to enable the namespace without assigning it a node,required"`
	NamespaceID int64  `json:"namespace_id"     jsonschema:"Numeric ID of the namespace to index on the node. GitLab indexes its root namespace,required"`
	Search      *bool  `json:"search,omitempty" jsonschema:"Whether searches use the namespace's index: true enables it for searching, false leaves it indexed only"`
}

// nodeNamespaceAddBody is the body of the assignment: the path carries the
// node and the namespace.
type nodeNamespaceAddBody struct {
	Search *bool `json:"search,omitempty"`
}

// NodeNamespaceRemoveInput names a node and the namespace it stops indexing.
// NodeID is a pointer because 0 removes the index from every node, so a call
// that leaves the node out must never be read as 0.
type NodeNamespaceRemoveInput struct {
	NodeID      *int64 `json:"node_id"      jsonschema:"ID of the Zoekt node, from admin.zoekt_node_list, or 0 to remove the namespace's index from every node,required"`
	NamespaceID int64  `json:"namespace_id" jsonschema:"Numeric ID of the top-level namespace whose index is removed. GitLab finds nothing to remove for a subgroup,required"`
}

// NamespaceUpdateInput names an enabled namespace and the replica count to
// override its own with, or none to drop the override.
type NamespaceUpdateInput struct {
	NamespaceID              toolutil.StringOrInt `json:"namespace_id"                          jsonschema:"ID or full path of the namespace enabled for exact code search. GitLab reads its root namespace,required"`
	NumberOfReplicasOverride *int64               `json:"number_of_replicas_override,omitempty" jsonschema:"Number of replicas to keep of the namespace's index, 1 or more. Leave it out to remove the override, so the namespace takes the instance's replica count again"`
}

// namespaceUpdateBody is the body of an override's update. The override is
// always sent, so a call that leaves it out sends null, which is how GitLab
// is told to remove it.
type namespaceUpdateBody struct {
	NumberOfReplicasOverride *int64 `json:"number_of_replicas_override"`
}

// ProjectIndexInput names the project whose repository is indexed.
type ProjectIndexInput struct {
	ProjectID int64 `json:"project_id" jsonschema:"Numeric ID of the project to index,required"`
}

// Node is one Zoekt node, as API::Entities::Search::Zoekt::Node renders it.
type Node struct {
	ID            int64  `json:"id"`
	IndexBaseURL  string `json:"index_base_url"`
	SearchBaseURL string `json:"search_base_url"`
}

// NodeListOutput is every Zoekt node of the instance, answered whole rather
// than by page.
type NodeListOutput struct {
	toolutil.HintableOutput
	Nodes []Node `json:"nodes"`
}

// IndexedNamespace is one namespace enabled for exact code search, as
// API::Entities::Search::Zoekt::IndexedNamespace renders it. The node is
// the one the request named, and null when it named none; zoekt_shard_id is
// GitLab's deprecated spelling of zoekt_node_id and carries the same value.
type IndexedNamespace struct {
	toolutil.HintableOutput
	ID                       int64  `json:"id"`
	ZoektShardID             *int64 `json:"zoekt_shard_id,omitempty"`
	ZoektNodeID              *int64 `json:"zoekt_node_id,omitempty"`
	NamespaceID              int64  `json:"namespace_id"`
	NumberOfReplicasOverride *int64 `json:"number_of_replicas_override,omitempty"`
}

// IndexedNamespaceListOutput is the namespaces one node indexes, the twenty
// enabled most recently at most.
type IndexedNamespaceListOutput struct {
	toolutil.HintableOutput
	Namespaces []IndexedNamespace `json:"namespaces"`
}

// ProjectIndexOutput is the ID of the background job GitLab queued to index
// the project.
type ProjectIndexOutput struct {
	toolutil.HintableOutput
	JobID string `json:"job_id"`
}

// ListNodes lists every Zoekt node, through GET /admin/zoekt/shards.
func ListNodes(ctx context.Context, client *gitlabclient.Client, _ NodeListInput) (NodeListOutput, error) {
	if err := ctx.Err(); err != nil {
		return NodeListOutput{}, err
	}
	var nodes []Node
	if err := send(ctx, client, opNodeList, http.MethodGet, nodesPath, nil, &nodes); err != nil {
		return NodeListOutput{}, err
	}
	if nodes == nil {
		nodes = []Node{}
	}
	return NodeListOutput{Nodes: nodes}, nil
}

// ListNodeNamespaces lists the namespaces a node indexes, the twenty enabled
// most recently at most, through GET
// /admin/zoekt/shards/:node_id/indexed_namespaces.
func ListNodeNamespaces(ctx context.Context, client *gitlabclient.Client, input NodeNamespaceListInput) (IndexedNamespaceListOutput, error) {
	if err := ctx.Err(); err != nil {
		return IndexedNamespaceListOutput{}, err
	}
	if input.NodeID <= 0 {
		return IndexedNamespaceListOutput{}, toolutil.ErrRequiredInt64(opNodeNamespaceList, paramNodeID)
	}
	var namespaces []IndexedNamespace
	if err := send(ctx, client, opNodeNamespaceList, http.MethodGet, fmt.Sprintf(nodeNamespacesPath, input.NodeID), nil, &namespaces); err != nil {
		return IndexedNamespaceListOutput{}, err
	}
	if namespaces == nil {
		namespaces = []IndexedNamespace{}
	}
	return IndexedNamespaceListOutput{Namespaces: namespaces}, nil
}

// AssignNodeNamespace enables a namespace's root namespace for exact code search
// and assigns its index to a node, through PUT
// /admin/zoekt/shards/:node_id/indexed_namespaces/:namespace_id. GitLab reads
// node_id 0 as no node: it creates only the enabled namespace and answers
// zoekt_node_id null (ee/lib/api/admin/search/zoekt.rb).
func AssignNodeNamespace(ctx context.Context, client *gitlabclient.Client, input NodeNamespaceAssignInput) (IndexedNamespace, error) {
	nodeID, err := requireNodeNamespace(ctx, opNodeNamespaceAssign, input.NodeID, input.NamespaceID)
	if err != nil {
		return IndexedNamespace{}, err
	}
	var out IndexedNamespace
	path := fmt.Sprintf(nodeNamespacePath, nodeID, input.NamespaceID)
	err = send(ctx, client, opNodeNamespaceAssign, http.MethodPut, path, nodeNamespaceAddBody{Search: input.Search}, &out)
	return out, err
}

// RemoveNodeNamespace deletes a namespace's index from a node and disables
// the namespace for exact code search, through DELETE
// /admin/zoekt/shards/:node_id/indexed_namespaces/:namespace_id. GitLab reads
// node_id 0 as every node: it skips the node lookup and deletes the
// namespace's indices wherever they are. It looks the enabled namespace up by
// the namespace as its root, so a subgroup's ID removes nothing and is still
// answered 204.
func RemoveNodeNamespace(ctx context.Context, client *gitlabclient.Client, input NodeNamespaceRemoveInput) error {
	nodeID, err := requireNodeNamespace(ctx, opNodeNamespaceRemove, input.NodeID, input.NamespaceID)
	if err != nil {
		return err
	}
	path := fmt.Sprintf(nodeNamespacePath, nodeID, input.NamespaceID)
	return send(ctx, client, opNodeNamespaceRemove, http.MethodDelete, path, nil, nil)
}

// UpdateNamespace sets, or with no value removes, the override of an enabled
// namespace's replica count, through PATCH /admin/zoekt/namespaces/:id.
func UpdateNamespace(ctx context.Context, client *gitlabclient.Client, input NamespaceUpdateInput) (IndexedNamespace, error) {
	if err := ctx.Err(); err != nil {
		return IndexedNamespace{}, err
	}
	namespace := strings.TrimSpace(input.NamespaceID.String())
	if namespace == "" {
		return IndexedNamespace{}, toolutil.ErrRequiredString(opNamespaceUpdate, paramNamespaceID)
	}
	if err := toolutil.RejectTraversalArg(opNamespaceUpdate, paramNamespaceID, namespace); err != nil {
		return IndexedNamespace{}, err
	}
	if input.NumberOfReplicasOverride != nil && *input.NumberOfReplicasOverride < 1 {
		return IndexedNamespace{}, fmt.Errorf("%s must be 1 or more: leave it out to remove the override", paramReplicas)
	}
	var out IndexedNamespace
	path := fmt.Sprintf(enabledNamespacePath, gl.PathEscape(namespace))
	body := namespaceUpdateBody{NumberOfReplicasOverride: input.NumberOfReplicasOverride}
	err := send(ctx, client, opNamespaceUpdate, http.MethodPatch, path, body, &out)
	return out, err
}

// IndexProject queues the indexing of a project's repository in Zoekt,
// through PUT /admin/zoekt/projects/:project_id/index.
func IndexProject(ctx context.Context, client *gitlabclient.Client, input ProjectIndexInput) (ProjectIndexOutput, error) {
	if err := ctx.Err(); err != nil {
		return ProjectIndexOutput{}, err
	}
	if input.ProjectID <= 0 {
		return ProjectIndexOutput{}, toolutil.ErrRequiredInt64(opProjectIndex, paramProjectID)
	}
	var out ProjectIndexOutput
	err := send(ctx, client, opProjectIndex, http.MethodPut, fmt.Sprintf(projectIndexPath, input.ProjectID), nil, &out)
	return out, err
}

// requireNodeNamespace refuses, before any request, a call that has ended,
// names no node or a negative one, or names no namespace, and answers the
// node to send. A node of 0 is GitLab's own value for no node on the
// assignment and every node on the removal, so it is sent as it is, but only
// when the caller named it: a node left out is refused rather than read as 0,
// which on the removal would delete the namespace's index from every node.
func requireNodeNamespace(ctx context.Context, op string, nodeID *int64, namespaceID int64) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if nodeID == nil {
		return 0, fmt.Errorf("%s: %s is required: a node ID from admin.zoekt_node_list, or 0 as the action's description says", op, paramNodeID)
	}
	if *nodeID < 0 {
		return 0, fmt.Errorf("%s: %s must be 0 or a node ID from admin.zoekt_node_list, got %d", op, paramNodeID, *nodeID)
	}
	if namespaceID <= 0 {
		return 0, toolutil.ErrRequiredInt64(op, paramNamespaceID)
	}
	return *nodeID, nil
}

// send sends one Zoekt request and decodes its answer into out, when out is
// not nil.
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
		return toolutil.WrapErrWithHint(op, err, hintAdmin)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
