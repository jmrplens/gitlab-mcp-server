// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupepicboards

import (
	"context"
	"fmt"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The two routes of an epic board's lists, which ee/lib/api/epic_boards.rb
// mounts. client-go's GroupEpicBoardsService models the boards and not their
// lists, so both requests are built here and decoded into [boardListAPI],
// which carries the list_type and collapsed keys gl.BoardList lacks.
const (
	boardListsPathFormat = "groups/%s/epic_boards/%d/lists"
	boardListPathFormat  = "groups/%s/epic_boards/%d/lists/%d"
)

// boardListsHint is the hint a refused board list read carries. GitLab lists
// the label lists of a board only: its open and closed lists are not among
// them, and their IDs answer 404.
const boardListsHint = "verify board_id with group.epic_board_list; GitLab lists only an epic board's label lists, not its open and closed lists, and epic boards need GitLab Premium or Ultimate"

// ListListsInput names the epic board whose lists are listed.
type ListListsInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	BoardID int64                `json:"board_id" jsonschema:"Epic board ID,required"`
	toolutil.PaginationInput
}

// GetListInput names one list of an epic board.
type GetListInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	BoardID int64                `json:"board_id" jsonschema:"Epic board ID,required"`
	ListID  int64                `json:"list_id" jsonschema:"ID of a label list of the board,required"`
}

// ListsOutput is a page of an epic board's label lists.
type ListsOutput struct {
	toolutil.HintableOutput
	BoardID    int64                     `json:"board_id"`
	Lists      []BoardListOutput         `json:"lists"`
	Pagination toolutil.PaginationOutput `json:"pagination"`
}

// ListOutputItem is one label list of an epic board.
type ListOutputItem struct {
	toolutil.HintableOutput
	BoardID int64 `json:"board_id"`
	BoardListOutput
}

// requireBoard checks the group and the board a list action names. The
// handlers escape the group where they format the path, so the request's
// route reads off the format and the input it fills.
func requireBoard(ctx context.Context, op string, groupID toolutil.StringOrInt, boardID int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if groupID == "" {
		return toolutil.ErrRequiredString(op, "group_id")
	}
	if boardID <= 0 {
		return toolutil.ErrRequiredInt64(op, "board_id")
	}
	return nil
}

// ListLists lists a page of an epic board's label lists, through GET
// /groups/:id/epic_boards/:board_id/lists.
func ListLists(ctx context.Context, client *gitlabclient.Client, input ListListsInput) (ListsOutput, error) {
	const op = "groupEpicBoardListList"
	if err := requireBoard(ctx, op, input.GroupID, input.BoardID); err != nil {
		return ListsOutput{}, err
	}
	opts := &gl.ListOptions{}
	toolutil.ApplyListOptions(opts, input.PaginationInput, toolutil.KeysetPaginationInput{})
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(boardListsPathFormat, gl.PathEscape(string(input.GroupID)), input.BoardID), opts, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListsOutput{}, toolutil.WrapErr(op, err)
	}
	var lists []*boardListAPI
	resp, err := client.GL().Do(req, &lists)
	if err != nil {
		return ListsOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, boardListsHint)
	}
	out := ListsOutput{BoardID: input.BoardID, Lists: make([]BoardListOutput, 0, len(lists)), Pagination: toolutil.PaginationFromResponse(resp)}
	for _, l := range lists {
		if l != nil {
			out.Lists = append(out.Lists, convertBoardList(l))
		}
	}
	return out, nil
}

// GetList reads one label list of an epic board, through GET
// /groups/:id/epic_boards/:board_id/lists/:list_id.
func GetList(ctx context.Context, client *gitlabclient.Client, input GetListInput) (ListOutputItem, error) {
	const op = "groupEpicBoardListGet"
	if err := requireBoard(ctx, op, input.GroupID, input.BoardID); err != nil {
		return ListOutputItem{}, err
	}
	if input.ListID <= 0 {
		return ListOutputItem{}, toolutil.ErrRequiredInt64(op, "list_id")
	}
	req, err := client.GL().NewRequest(http.MethodGet, fmt.Sprintf(boardListPathFormat, gl.PathEscape(string(input.GroupID)), input.BoardID, input.ListID), nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return ListOutputItem{}, toolutil.WrapErr(op, err)
	}
	list := new(boardListAPI)
	if _, err = client.GL().Do(req, list); err != nil {
		return ListOutputItem{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound,
			"verify list_id with group.epic_board_list_list; "+boardListsHint)
	}
	return ListOutputItem{BoardID: input.BoardID, BoardListOutput: convertBoardList(list)}, nil
}
