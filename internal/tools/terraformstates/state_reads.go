// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package terraformstates

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The documents of the two reads.
//
// Both are this package's rather than client-go's. Its List asks for the
// connection with no first, no after, no count and no pageInfo: GitLab caps a
// connection at 100 nodes, so a project holding more states read as holding
// 100 and no more, with nothing to ask for the rest by. ListWithOptions pages
// since v3.72.0 and selects no count. And neither of them nor its Get selects
// who holds the lock, who wrote the latest version, the job that did, whether
// the state is protected, or the versions before the latest.
//
// GitLab refuses a whole document for one field it does not have, so each read
// has two. Everything the base selection asks for is served from GitLab 17.0,
// the oldest release read, on; protectionRuleExists came with 19.0 as an
// experiment, and permanentDeletionAt, an experiment too, and the versions
// with 19.5. A release that refuses the newer document is sent the base one,
// which costs GitLab nothing twice: it refuses a document before running it.
// The same step is what keeps both reads working if GitLab withdraws an
// experiment.

// userSelection is what a state publishes of a user it names.
const userSelection = `id
          username
          name
          webUrl`

// versionSelection is one version of a state. The job needs read_build on the
// project it ran in, which need not be the state's own, and is null without it.
const versionSelection = `serial
        downloadPath
        createdAt
        updatedAt
        createdByUser {
          ` + userSelection + `
        }
        job {
          id
          name
          webPath
        }`

// stateBaseSelection is a state as every release serves it.
const stateBaseSelection = `name
      createdAt
      updatedAt
      lockedAt
      deletedAt
      lockedByUser {
          ` + userSelection + `
      }
      latestVersion {
        ` + versionSelection + `
      }`

// stateFullSelection is a state as GitLab 19.5 serves it.
const stateFullSelection = stateBaseSelection + `
      permanentDeletionAt
      protectionRuleExists`

// listStatesHead and listStatesTail are the connection either list document
// asks for, around the selection of one state.
const (
	listStatesHead = `
query($fullPath: ID!, $first: Int, $after: String) {
  project(fullPath: $fullPath) {
    terraformStates(first: $first, after: $after) {
      count
      nodes {
      `
	listStatesTail = `
      }
      pageInfo {
        hasNextPage
        endCursor
      }
    }
  }
}`
)

// listStatesQuery and listStatesBaseQuery are the list's two documents.
const (
	listStatesQuery     = listStatesHead + stateFullSelection + listStatesTail
	listStatesBaseQuery = listStatesHead + stateBaseSelection + listStatesTail
)

// getStateQuery reads one state with a page of its versions, newest first.
const getStateQuery = `
query($fullPath: ID!, $name: String!, $first: Int, $after: String) {
  project(fullPath: $fullPath) {
    terraformState(name: $name) {
      ` + stateFullSelection + `
      versions(first: $first, after: $after) {
        nodes {
        ` + versionSelection + `
        }
        pageInfo {
          hasNextPage
          endCursor
        }
      }
    }
  }
}`

// getStateBaseQuery reads one state of a release before 19.5.
const getStateBaseQuery = `
query($fullPath: ID!, $name: String!) {
  project(fullPath: $fullPath) {
    terraformState(name: $name) {
      ` + stateBaseSelection + `
    }
  }
}`

// userNode is a user as [userSelection] selects it.
type userNode struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	WebURL   string `json:"webUrl"`
}

// jobNode is the job that wrote a version.
type jobNode struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	WebPath string `json:"webPath"`
}

// versionNode is a version as [versionSelection] selects it.
type versionNode struct {
	Serial        uint64    `json:"serial"`
	DownloadPath  string    `json:"downloadPath"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	CreatedByUser *userNode `json:"createdByUser"`
	Job           *jobNode  `json:"job"`
}

// stateBaseNode is a state as [stateBaseSelection] selects it. A null time is
// decoded into the zero time, which [toolutil.RFC3339] writes as nothing.
type stateBaseNode struct {
	Name          string      `json:"name"`
	LatestVersion versionNode `json:"latestVersion"`
	CreatedAt     time.Time   `json:"createdAt"`
	UpdatedAt     time.Time   `json:"updatedAt"`
	DeletedAt     time.Time   `json:"deletedAt"`
	LockedAt      time.Time   `json:"lockedAt"`
	LockedByUser  *userNode   `json:"lockedByUser"`
}

// stateNode is a state as [stateFullSelection] selects it.
type stateNode struct {
	stateBaseNode
	PermanentDeletionAt  time.Time `json:"permanentDeletionAt"`
	ProtectionRuleExists bool      `json:"protectionRuleExists"`
}

// stateDetailNode is a state as [getStateQuery] selects it.
type stateDetailNode struct {
	stateNode
	Versions struct {
		Nodes    []*versionNode                     `json:"nodes"`
		PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
	} `json:"versions"`
}

// stateConverter is what a read decodes a state as: the shape of the document
// it sent, each knowing how to become the one output item.
type stateConverter interface {
	item() StateItem
}

// user converts a user GitLab names, or nil for none.
func (u *userNode) user() *UserRef {
	if u == nil {
		return nil
	}
	return &UserRef{ID: gidNumber(u.ID), Username: u.Username, Name: u.Name, WebURL: u.WebURL}
}

// job converts the job that wrote a version, or nil for none.
func (j *jobNode) job() *JobRef {
	if j == nil {
		return nil
	}
	return &JobRef{ID: gidNumber(j.ID), Name: j.Name, WebPath: j.WebPath}
}

// gidNumber is the number a global ID ends in, or zero for what is not one,
// which GitLab never sends.
func gidNumber(gid string) int64 {
	_, id, _ := toolutil.ParseGID(gid)
	return id
}

// item converts one version.
func (v versionNode) item() VersionItem {
	return VersionItem{
		Serial:       v.Serial,
		DownloadPath: v.DownloadPath,
		CreatedAt:    toolutil.RFC3339(v.CreatedAt),
		UpdatedAt:    toolutil.RFC3339(v.UpdatedAt),
		CreatedBy:    v.CreatedByUser.user(),
		Job:          v.Job.job(),
	}
}

// item converts what every release serves of a state.
func (n stateBaseNode) item() StateItem {
	latest := n.LatestVersion.item()
	return StateItem{
		Name:                   n.Name,
		LatestSerial:           latest.Serial,
		DownloadPath:           latest.DownloadPath,
		LatestVersionCreatedAt: latest.CreatedAt,
		LatestVersionUpdatedAt: latest.UpdatedAt,
		LatestVersionCreatedBy: latest.CreatedBy,
		LatestVersionJob:       latest.Job,
		CreatedAt:              toolutil.RFC3339(n.CreatedAt),
		UpdatedAt:              toolutil.RFC3339(n.UpdatedAt),
		LockedAt:               toolutil.RFC3339(n.LockedAt),
		LockedBy:               n.LockedByUser.user(),
		DeletedAt:              toolutil.RFC3339(n.DeletedAt),
	}
}

// item converts a state with what 19.5 adds.
func (n stateNode) item() StateItem {
	item := n.stateBaseNode.item()
	item.PermanentDeletionAt = toolutil.RFC3339(n.PermanentDeletionAt)
	item.ProtectionRuleExists = new(n.ProtectionRuleExists)
	return item
}

// item converts a state read on its own, with its page of versions, less any
// version GitLab answered null, which it counts, as it does a list that is null
// itself: a state read without them would otherwise read as one that has no
// more than are shown.
func (n stateDetailNode) item() StateItem {
	item := n.stateNode.item()
	item.Versions = toolutil.NestedNodes(n.Versions.Nodes, versionNode.item)
	item.versionsNulled = toolutil.HiddenNodes(n.Versions.Nodes)
	item.VersionsPagination = new(toolutil.ForwardPageInfoToOutput(n.Versions.PageInfo))
	return item
}

// List.

// listStatesResponse is the answer to either list document. The project is a
// pointer because GitLab answers null for a project it does not find or does
// not show the caller, which is client-go's not-found too.
type listStatesResponse[N stateConverter] struct {
	Data struct {
		Project *struct {
			TerraformStates struct {
				Count    int                                `json:"count"`
				Nodes    []*N                               `json:"nodes"`
				PageInfo toolutil.GraphQLRawForwardPageInfo `json:"pageInfo"`
			} `json:"terraformStates"`
		} `json:"project"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// List retrieves one page of a project's Terraform states.
func List(ctx context.Context, client *gitlabclient.Client, input ListInput) (ListOutput, error) {
	out, err := listPage[stateNode](ctx, client, listStatesQuery, input)
	if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
		return listPage[stateBaseNode](ctx, client, listStatesBaseQuery, input)
	}
	return out, err
}

// listPage sends document and decodes each state as N, the shape it selects.
// The document is a parameter so a test can hand it one declaring no page
// variables, the one way they can be refused.
func listPage[N stateConverter](ctx context.Context, client *gitlabclient.Client, document string, input ListInput) (ListOutput, error) {
	pageVars, err := input.Variables(document)
	if err != nil {
		return ListOutput{}, toolutil.WrapErr(listOperation, err)
	}
	var resp listStatesResponse[N]
	_, err = client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: toolutil.MergeVariables(pageVars, map[string]any{"fullPath": input.ProjectPath}),
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return ListOutput{}, toolutil.WrapErrWithMessage(listOperation, err)
	}
	return listOutput(resp)
}

// listOutput reads the answer to a list document. GitLab answers a document it
// refused with HTTP 200 and a top-level errors array, which client-go does not
// turn into an error, and a project it does not find or does not show the
// caller with a null project, which is reported the way a 404 is, hint
// included, since that is what client-go's list reported it as. A request that
// failed over HTTP says neither, so it carries no hint. Errors beside a project
// it did answer are about a state or a field it could not resolve, which costs
// the page that alone, unless it is the list of states that is null.
func listOutput[N stateConverter](resp listStatesResponse[N]) (ListOutput, error) {
	project := resp.Data.Project
	if project == nil {
		if refusal := toolutil.GraphQLTopLevelError(listOperation, resp.Errors); refusal != nil {
			return ListOutput{}, refusal
		}
		return ListOutput{}, toolutil.WrapErrWithStatusHint(listOperation, gl.ErrNotFound, http.StatusNotFound, listNotFoundHint)
	}
	if project.TerraformStates.Nodes == nil {
		return ListOutput{}, toolutil.GraphQLNullList(listOperation, "the project's Terraform states", resp.Errors)
	}
	items, nulled := toolutil.NodesAnswered(project.TerraformStates.Nodes, N.item)
	partial, err := toolutil.GraphQLPartialPage(listOperation, resp.Errors, len(items), nulled)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{
		States:     items,
		Count:      project.TerraformStates.Count,
		Pagination: toolutil.ForwardPageInfoToOutput(project.TerraformStates.PageInfo),
		partial:    partial,
	}, nil
}

// Get.

// getStateResponse is the answer to either get document. GitLab answers a
// state it does not find with null, as it does a project.
type getStateResponse[N stateConverter] struct {
	Data struct {
		Project *struct {
			TerraformState *N `json:"terraformState"`
		} `json:"project"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// Get retrieves a specific Terraform state with a page of its versions.
//
// A release before 19.5 serves no versions, so it is read with the base
// document, unless the caller asked for a page of them: answering that with
// the state alone would read as a state with no versions.
func Get(ctx context.Context, client *gitlabclient.Client, input GetInput) (StateItem, error) {
	page := map[string]any{"first": toolutil.GraphQLPaginationInput{First: input.VersionsFirst}.EffectiveFirst()}
	if input.VersionsAfter != "" {
		page["after"] = input.VersionsAfter
	}
	state, err := getState[stateDetailNode](ctx, client, getStateQuery, input, page)
	if errors.Is(err, toolutil.ErrGraphQLFieldNotServed) {
		if input.VersionsFirst != nil || input.VersionsAfter != "" {
			return StateItem{}, fmt.Errorf("%w. This GitLab does not list the versions of a state, which needs GitLab 19.5: omit versions_first and versions_after to read the state with its latest version", err)
		}
		return getState[stateBaseNode](ctx, client, getStateBaseQuery, input, nil)
	}
	return state, err
}

// getState sends document and decodes the state as N, the shape it selects.
// Errors beside a state GitLab did answer are about a field it could not
// resolve, which costs the state that field alone, and the card says so.
func getState[N stateConverter](ctx context.Context, client *gitlabclient.Client, document string, input GetInput, pageVars map[string]any) (StateItem, error) {
	var resp getStateResponse[N]
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query:     document,
		Variables: toolutil.MergeVariables(pageVars, map[string]any{"fullPath": input.ProjectPath, "name": input.Name}),
	}, &resp, gl.WithContext(ctx))
	if err != nil {
		return StateItem{}, toolutil.WrapErrWithMessage(getOperation, err)
	}
	refusal := toolutil.GraphQLTopLevelError(getOperation, resp.Errors)
	if resp.Data.Project == nil || resp.Data.Project.TerraformState == nil {
		if refusal != nil {
			return StateItem{}, refusal
		}
		return StateItem{}, toolutil.WrapErrWithStatusHint(getOperation, gl.ErrNotFound, http.StatusNotFound, getNotFoundHint)
	}
	state := (*resp.Data.Project.TerraformState).item()
	if refusal != nil {
		state.partial = refusal.Error()
	}
	return state, nil
}
