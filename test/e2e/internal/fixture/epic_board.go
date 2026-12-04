// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// epic_board.go builds an epic board with one label list. A fresh group has
// no epic board, and GitLab's REST lists of a board hold its label lists
// only, so the two reads of an epic board's lists need both: the board is
// made with epicBoardCreate and the list with epicBoardListCreate, since no
// REST route makes either.

package fixture

import (
	"strconv"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// EpicBoardList is an epic board a builder made in a group and the one label
// list it added to it.
type EpicBoardList struct {
	// GroupPath is the full path of the group the board belongs to.
	GroupPath string
	// BoardID is the board's numeric ID, which the epic board actions take.
	BoardID int64
	// ListID is the label list's numeric ID.
	ListID int64
	// LabelID is the group label the list is scoped to.
	LabelID int64
}

// The documents the epic board builder sends.
const (
	createEpicBoardMutation = `
mutation($groupPath: ID!, $name: String!) {
  epicBoardCreate(input: { groupPath: $groupPath, name: $name }) {
    epicBoard { id }
    errors
  }
}`
	createEpicBoardListMutation = `
mutation($boardId: BoardsEpicBoardID!, $labelId: LabelID!) {
  epicBoardListCreate(input: { boardId: $boardId, labelId: $labelId }) {
    list { id }
    errors
  }
}`
)

// NewEpicBoardLabelList makes an epic board in the group and adds a list
// scoped to the label. Both go with the group, so nothing is registered.
func NewEpicBoardLabelList(e *harness.Env, group Group, label GroupLabel) EpicBoardList {
	e.T.Helper()

	var board struct {
		EpicBoardCreate struct {
			EpicBoard *struct {
				ID string `json:"id"`
			} `json:"epicBoard"`
			Errors []string `json:"errors"`
		} `json:"epicBoardCreate"`
	}
	if err := mutate(e, createEpicBoardMutation, map[string]any{"groupPath": group.Path, "name": e.Name("epic-board")}, &board); err != nil {
		e.T.Fatalf("creating an epic board in %s: %v", group.Path, err)
	}
	created := board.EpicBoardCreate
	if len(created.Errors) > 0 || created.EpicBoard == nil {
		e.T.Fatalf("GitLab refused the epic board in %s: %s", group.Path, strings.Join(created.Errors, "; "))
	}

	var list struct {
		EpicBoardListCreate struct {
			List *struct {
				ID string `json:"id"`
			} `json:"list"`
			Errors []string `json:"errors"`
		} `json:"epicBoardListCreate"`
	}
	vars := map[string]any{"boardId": created.EpicBoard.ID, "labelId": "gid://gitlab/Label/" + strconv.FormatInt(label.ID, 10)}
	if err := mutate(e, createEpicBoardListMutation, vars, &list); err != nil {
		e.T.Fatalf("adding a label list to epic board %s: %v", created.EpicBoard.ID, err)
	}
	added := list.EpicBoardListCreate
	if len(added.Errors) > 0 || added.List == nil {
		e.T.Fatalf("GitLab refused the label list on epic board %s: %s", created.EpicBoard.ID, strings.Join(added.Errors, "; "))
	}

	boardID, err := gidNumber(created.EpicBoard.ID)
	if err != nil {
		e.T.Fatalf("reading the board id out of %q: %v", created.EpicBoard.ID, err)
	}
	listID, err := gidNumber(added.List.ID)
	if err != nil {
		e.T.Fatalf("reading the list id out of %q: %v", added.List.ID, err)
	}
	return EpicBoardList{GroupPath: group.Path, BoardID: boardID, ListID: listID, LabelID: label.ID}
}
