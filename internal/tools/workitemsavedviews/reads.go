// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package workitemsavedviews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two reads.
//
// client-go's list takes the page and nothing else, and neither of its reads
// selects who wrote a view, when it last changed or the address it is shared
// by, so both are documents of this package. They need the GitLab client-go's
// need: every field and argument here was read from GitLab's type and resolver
// at each tag, the search, the subscription filter and the sort are there from
// 18.7 and the author and the update time arrived in 18.10 with isPrivate,
// which client-go's documents select too. lastUpdatedBy came with them as an
// experiment and is left out, since GitLab refuses a whole document once an
// experiment is removed.

// savedViewSelection is what both reads select of a view.
const savedViewSelection = `id
        name
        description
        isPrivate
        subscribed
        sort
        displaySettings
        shareUrl
        updatedAt
        author {
          id
          username
          name
          webUrl
        }`

// queryListSavedViews reads one page of a namespace's views. It selects no
// filters and no warnings about them: GitLab resolves each for one view per
// request and answers the rest with an error.
const queryListSavedViews = `
query($fullPath: ID!, $search: String, $subscribedOnly: Boolean, $sort: WorkItemsSavedViewsSort, $first: Int, $after: String, $last: Int, $before: String) {
  namespace(fullPath: $fullPath) {
    savedViews(first: $first, after: $after, last: $last, before: $before, search: $search, subscribedOnly: $subscribedOnly, sort: $sort) {
      nodes {
        ` + savedViewSelection + `
      }
      pageInfo {
        hasNextPage
        hasPreviousPage
        endCursor
        startCursor
      }
    }
  }
}
`

// queryGetSavedView reads one view with its filters and what GitLab warns of
// in them.
const queryGetSavedView = `
query($fullPath: ID!, $id: WorkItemsSavedViewsSavedViewID!) {
  namespace(fullPath: $fullPath) {
    savedViews(id: $id) {
      nodes {
        ` + savedViewSelection + `
        filters
        filterWarnings {
          field
          message
        }
      }
    }
  }
}
`

// The labels the two reads report their errors under.
const (
	operationGet  = "get_work_item_saved_view"
	operationList = "list_work_item_saved_views"
)

// sortRelativePosition is the order the user arranged their own views in.
const sortRelativePosition = "RELATIVE_POSITION"

// gqlSavedView is a view as [savedViewSelection] selects it.
type gqlSavedView struct {
	ID              string          `json:"id"`
	Name            string          `json:"name"`
	Description     string          `json:"description"`
	IsPrivate       bool            `json:"isPrivate"`
	Subscribed      bool            `json:"subscribed"`
	Sort            string          `json:"sort"`
	DisplaySettings json.RawMessage `json:"displaySettings"`
	ShareURL        string          `json:"shareUrl"`
	UpdatedAt       string          `json:"updatedAt"`
	Author          *gqlAuthor      `json:"author"`
}

// gqlAuthor is the user who wrote a view, null for one GitLab does not show
// the caller.
type gqlAuthor struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	WebURL   string `json:"webUrl"`
}

// gqlSavedViewDetail is a view as [queryGetSavedView] selects it.
type gqlSavedViewDetail struct {
	gqlSavedView
	Filters        json.RawMessage  `json:"filters"`
	FilterWarnings []gqlFilterIssue `json:"filterWarnings"`
}

// gqlFilterIssue is one warning about a filter's value.
type gqlFilterIssue struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// gqlSavedViewPage is the page [queryListSavedViews] answers. A null node is a
// view GitLab could not resolve: one the caller may not read is left out of the
// connection rather than answered null.
type gqlSavedViewPage struct {
	Nodes    []*gqlSavedView             `json:"nodes"`
	PageInfo toolutil.GraphQLRawPageInfo `json:"pageInfo"`
}

// gqlSavedViewMatch is the one view [queryGetSavedView] answers, or none.
type gqlSavedViewMatch struct {
	Nodes []*gqlSavedViewDetail `json:"nodes"`
}

// savedViewsResponse is the answer to either document: the namespace, null for
// one GitLab does not find or does not show the caller, and its views as the
// document selects them, null when GitLab could not resolve them.
type savedViewsResponse[V any] struct {
	Data struct {
		Namespace *struct {
			SavedViews *V `json:"savedViews"`
		} `json:"namespace"`
	} `json:"data"`
	Errors []toolutil.GraphQLError `json:"errors"`
}

// item converts the fields both reads select.
func (v gqlSavedView) item() Item {
	item := Item{
		ID:              gidNumber(v.ID),
		GID:             v.ID,
		Name:            v.Name,
		Description:     v.Description,
		IsPrivate:       v.IsPrivate,
		Subscribed:      v.Subscribed,
		Sort:            v.Sort,
		DisplaySettings: decodeRaw(v.DisplaySettings),
		ShareURL:        v.ShareURL,
		UpdatedAt:       v.UpdatedAt,
	}
	if v.Author != nil {
		item.Author = &Author{ID: gidNumber(v.Author.ID), Username: v.Author.Username, Name: v.Author.Name, WebURL: v.Author.WebURL}
	}
	return item
}

// item converts a view read on its own, filters included.
func (v gqlSavedViewDetail) item() Item {
	item := v.gqlSavedView.item()
	item.Filters = decodeRaw(v.Filters)
	for _, warning := range v.FilterWarnings {
		item.FilterWarnings = append(item.FilterWarnings, FilterWarning(warning))
	}
	return item
}

// gidNumber is the number a global ID ends in, or zero for one that is not a
// global ID, which GitLab never sends and the gid beside it would show.
func gidNumber(gid string) int64 {
	_, id, _ := toolutil.ParseGID(gid)
	return id
}

// readSavedViews sends one of the two documents and returns the views of the
// namespace it answers, null included, with what GitLab said beside them.
// GitLab answers a document it refused with HTTP 200 and a top-level errors
// array, and a namespace it does not find or does not show the caller with
// null, which is reported as client-go reports it, by [gl.ErrNotFound], with
// the hint of the read that asked. A request that failed over HTTP says nothing
// of the namespace or the view, so it carries no hint.
func readSavedViews[V any](ctx context.Context, client *gitlabclient.Client, operation, document, missingHint string, vars map[string]any) (*V, []toolutil.GraphQLError, error) {
	var resp savedViewsResponse[V]
	_, err := client.GL().GraphQL.Do(gl.GraphQLQuery{Query: document, Variables: vars}, &resp, gl.WithContext(ctx))
	if err != nil {
		return nil, nil, toolutil.WrapErr(operation, err)
	}
	if resp.Data.Namespace == nil {
		if refused := toolutil.GraphQLTopLevelError(operation, resp.Errors); refused != nil {
			return nil, nil, refused
		}
		return nil, nil, toolutil.WrapErrWithHint(operation, gl.ErrNotFound, missingHint)
	}
	return resp.Data.Namespace.SavedViews, resp.Errors, nil
}

// namespaceViews is what either read calls the list it asked for.
const namespaceViews = "the namespace's saved views"

// getView reads one view with its filters. Errors beside a view GitLab did
// answer are about a field it could not resolve, which costs the view that
// field alone: the card says so, since a view without its filters would
// otherwise read as one that has none. A list answered null does not say that
// the view does not exist, as an empty one does.
func getView(ctx context.Context, client *gitlabclient.Client, namespacePath string, id int64) (GetOutput, error) {
	match, said, err := readSavedViews[gqlSavedViewMatch](ctx, client, operationGet, queryGetSavedView, notFoundHint, map[string]any{
		"fullPath": namespacePath,
		"id":       toolutil.FormatGID("WorkItems::SavedViews::SavedView", id),
	})
	if err != nil {
		return GetOutput{}, err
	}
	if match == nil || match.Nodes == nil {
		return GetOutput{}, toolutil.GraphQLNullList(operationGet, namespaceViews, said)
	}
	refused := toolutil.GraphQLTopLevelError(operationGet, said)
	if len(match.Nodes) == 0 || match.Nodes[0] == nil {
		if refused != nil {
			return GetOutput{}, refused
		}
		return GetOutput{}, toolutil.WrapErrWithHint(operationGet, gl.ErrNotFound, notFoundHint)
	}
	out := GetOutput{NamespacePath: namespacePath, SavedView: match.Nodes[0].item()}
	if refused != nil {
		out.partial = refused.Error()
	}
	return out, nil
}

// listViews reads one page of a namespace's views, less any GitLab answered
// null, which the card names. A connection answered null, or the list in it, is
// an error: read as a page, it would say the namespace has no views.
func listViews(ctx context.Context, client *gitlabclient.Client, namespacePath string, input ListInput) (ListOutput, error) {
	vars, err := input.listVariables(queryListSavedViews)
	if err != nil {
		return ListOutput{}, fmt.Errorf("%s: %w", operationList, err)
	}
	vars["fullPath"] = namespacePath
	page, said, err := readSavedViews[gqlSavedViewPage](ctx, client, operationList, queryListSavedViews, namespaceNotFoundHint, vars)
	if err != nil {
		return ListOutput{}, err
	}
	if page == nil || page.Nodes == nil {
		return ListOutput{}, toolutil.GraphQLNullList(operationList, namespaceViews, said)
	}
	views, nulled := toolutil.NodesAnswered(page.Nodes, gqlSavedView.item)
	partial, err := toolutil.GraphQLPartialPage(operationList, said, len(views), nulled)
	if err != nil {
		return ListOutput{}, err
	}
	return ListOutput{
		NamespacePath: namespacePath,
		SavedViews:    views,
		Pagination:    toolutil.PageInfoToOutput(page.PageInfo),
		partial:       partial,
	}, nil
}

// listVariables is the page and the filters the caller set. The relative
// position is refused without subscribed_only because
// WorkItems::SavedViews::SavedView.sort_by_attributes reads it for the views
// the user follows alone and falls back to the ID for any other listing, so
// the caller would read the wrong order as the one asked for.
func (i ListInput) listVariables(document string) (map[string]any, error) {
	if i.Sort == sortRelativePosition && !i.SubscribedOnly {
		return nil, errors.New("sort RELATIVE_POSITION is the order you arranged the views you follow in, and GitLab sorts any other listing by ID instead. Set subscribed_only to true, or sort by NAME_ASC or ID")
	}
	vars, err := i.Variables(document)
	if err != nil {
		return nil, err
	}
	if i.Search != "" {
		vars["search"] = i.Search
	}
	if i.SubscribedOnly {
		vars["subscribedOnly"] = true
	}
	if i.Sort != "" {
		vars["sort"] = i.Sort
	}
	return vars, nil
}
