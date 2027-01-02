// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// todo_test.go covers the to-do raised on an epic: the route it sends, the
// to-do it decodes, the 304 GitLab answers when the caller already has one,
// and the Markdown of both answers.
package epics

import (
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// TestCreateTodo_Success_DecodesTheTodo holds the action to its route and to
// the to-do GitLab answers.
func TestCreateTodo_Success_DecodesTheTodo(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v4/groups/my%2Fgroup/epics/2/todo", func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":31,"action_name":"marked","target_type":"Epic","target_url":"https://gitlab.example.com/groups/my/group/-/epics/2",`+
			`"target":{"title":"Roadmap"},"group":{"id":9,"name":"Group","path":"group","kind":"group","full_path":"my/group","parent_id":8,`+
			`"web_url":"https://gitlab.example.com/groups/my/group"},`+
			`"author":{"id":1,"username":"alice"},"body":"Roadmap","state":"pending","created_at":"2026-01-02T03:04:05Z"}`)
	})
	client := testutil.NewTestClient(t, mux)
	out, err := CreateTodo(t.Context(), client, TodoInput{FullPath: "my/group", IID: 2})
	if err != nil {
		t.Fatalf("CreateTodo() error: %v", err)
	}
	if out.AlreadyPending || out.ID != 31 || out.State != "pending" || out.TargetTitle != "Roadmap" || out.Author == nil || out.Author.Username != "alice" {
		t.Fatalf("CreateTodo() = %+v, want the pending to-do 31", out)
	}
	if out.Group == nil || out.Group.ID != 9 || out.Group.FullPath != "my/group" || out.Group.Kind != "group" || out.Group.ParentID != 8 {
		t.Errorf("CreateTodo().Group = %+v, want the group GitLab sent", out.Group)
	}
	md := FormatTodoMarkdown(out)
	if !strings.Contains(md, "To-do 31") || !strings.Contains(md, "&2 Roadmap") || !strings.Contains(md, "user.todo_list") || !strings.Contains(md, "my/group") {
		t.Errorf("Markdown = %s, want the to-do, its epic, its group and the list hint", md)
	}
}

// TestCreateTodo_AnswerWithoutItsObjects_LeavesThemOut holds a to-do GitLab
// answers without its target, group and author to an answer and a card that
// say what there is and leave the three out.
func TestCreateTodo_AnswerWithoutItsObjects_LeavesThemOut(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":31,"action_name":"marked","target_type":"Epic","target":null,"state":"pending"}`)
	}))
	out, err := CreateTodo(t.Context(), client, TodoInput{FullPath: "g", IID: 2})
	if err != nil {
		t.Fatalf("CreateTodo() error: %v", err)
	}
	if out.ID != 31 || out.TargetTitle != "" || out.Group != nil || out.Author != nil {
		t.Fatalf("CreateTodo() = %+v, want to-do 31 with no target title, group or author", out)
	}
	md := FormatTodoMarkdown(out)
	if !strings.Contains(md, "To-do 31") || !strings.Contains(md, "pending") {
		t.Errorf("Markdown = %s, want the to-do and its state", md)
	}
	for _, label := range []string{"**Group**", "**Author**"} {
		t.Run(label, func(t *testing.T) {
			if strings.Contains(md, label) {
				t.Errorf("Markdown = %s, want no %s row", md, label)
			}
		})
	}
}

// TestCreateTodo_NotModified_AnswersAlreadyPending holds the 304 GitLab
// answers to a caller who already has a pending to-do to an answer that says
// so, rather than to an error.
func TestCreateTodo_NotModified_AnswersAlreadyPending(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotModified)
	}))
	out, err := CreateTodo(t.Context(), client, TodoInput{FullPath: "g", IID: 2})
	if err != nil {
		t.Fatalf("CreateTodo() error: %v", err)
	}
	if !out.AlreadyPending || out.EpicIID != 2 || out.FullPath != "g" || out.ID != 0 {
		t.Fatalf("CreateTodo() = %+v, want already_pending on &2", out)
	}
	md := FormatTodoMarkdown(out)
	if !strings.Contains(md, "already pending") || !strings.Contains(md, "304") {
		t.Errorf("Markdown = %s, want the already pending card", md)
	}
}

// TestCreateTodo_UndecodableCapture_IsAnError holds a to-do whose captured
// author cannot be read to an error rather than to a half-filled answer. The
// key that does not decode is one client-go's Todo has no field for, so the
// SDK reads the answer and the capture is what refuses it.
func TestCreateTodo_UndecodableCapture_IsAnError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusCreated, `{"id":31,"author":{"id":1,"public_email":{"not":"a string"}}}`)
	}))
	if _, err := CreateTodo(t.Context(), client, TodoInput{FullPath: "g", IID: 2}); err == nil {
		t.Fatal("CreateTodo() error = nil, want the undecodable answer refused")
	}
}
