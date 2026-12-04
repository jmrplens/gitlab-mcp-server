// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// epic_board_test.go drives the epic board builder against the stub: the
// board made in the group by its path, the list scoped to the label by its
// global ID, and the two numbers read back off the answers.

package fixture

import "testing"

// The GraphQL answers the epic board builder's test scripts.
const (
	epicBoardCreated     = `{"data":{"epicBoardCreate":{"epicBoard":{"id":"gid://gitlab/Boards::EpicBoard/12"},"errors":[]}}}`
	epicBoardListCreated = `{"data":{"epicBoardListCreate":{"list":{"id":"gid://gitlab/Boards::EpicList/34"},"errors":[]}}}`
)

// TestNewEpicBoardLabelList_Created_ReadsTheBoardAndList drives the builder:
// one board in the group, one label list on it, and both numbers read back.
func TestNewEpicBoardLabelList_Created_ReadsTheBoardAndList(t *testing.T) {
	stub, e := detachedStub(t)
	stub.configure(func() { stub.graphqlAnswers = []string{epicBoardCreated, epicBoardListCreated} })

	got := NewEpicBoardLabelList(e, Group{Path: "e2e-group"}, GroupLabel{ID: 56})

	if want := (EpicBoardList{GroupPath: "e2e-group", BoardID: 12, ListID: 34, LabelID: 56}); got != want {
		t.Errorf("NewEpicBoardLabelList() = %+v, want %+v", got, want)
	}
	stub.configure(func() {
		if len(stub.graphqlVariables) != 2 {
			t.Fatalf("the builder sent %d documents, want the board and the list", len(stub.graphqlVariables))
		}
		if path := stub.graphqlVariables[0]["groupPath"]; path != "e2e-group" {
			t.Errorf("the board was made in %v, want the group's path", path)
		}
		list := stub.graphqlVariables[1]
		if list["boardId"] != "gid://gitlab/Boards::EpicBoard/12" || list["labelId"] != "gid://gitlab/Label/56" {
			t.Errorf("the list was made with %v, want the board and the label's global IDs", list)
		}
	})
}
