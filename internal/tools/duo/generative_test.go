// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

// The routes the generative actions send.
const (
	chatRoute            = "/api/v4/chat/completions"
	gitCommandRoute      = "/api/v4/ai/llm/git_command"
	completionsRoute     = "/api/v4/code_suggestions/completions"
	suggestionsOnRoute   = "/api/v4/code_suggestions/enabled"
	completionAnswerBody = `{"id":"id","model":{"engine":"vertex-ai","name":"code-gecko"},"object":"text_completion","created":1688557841,"choices":[{"text":"return a + b","index":0,"finish_reason":"length"}]}`
)

// TestAskChat_SendsTheQuestionAndReadsTheAnswer asserts that the question is
// posted with only the keys the caller set and that the JSON string GitLab
// presents comes back as text, or as the document it is when it is not one.
func TestAskChat_SendsTheQuestionAndReadsTheAnswer(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, `"Use git rebase -i."`, "")
	clean := true
	out, err := AskChat(t.Context(), client, ChatCompletionInput{
		Content: "How do I squash?", ResourceType: "issue", ResourceID: "12", WithCleanHistory: &clean,
		AdditionalContext: []ChatContextInput{{Category: "file", ID: "a.go", Content: "package a"}},
	})
	if err != nil {
		t.Fatalf("AskChat() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, chatRoute)
	assertBodyKeys(t, got, "content", "resource_type", "resource_id", "with_clean_history", "additional_context")
	if out.Response != "Use git rebase -i." {
		t.Errorf("Response = %q, want the answer text", out.Response)
	}
	object, _ := recordingClient(t, http.StatusCreated, `{"answer":"x"}`, "")
	if out, _ = AskChat(t.Context(), object, ChatCompletionInput{Content: "q"}); out.Response != `{"answer":"x"}` {
		t.Errorf("Response = %q, want the document kept as JSON", out.Response)
	}
}

// TestAskChat_EveryAttribute_IsSentUnderGitLabsName asserts that a question
// sets every attribute the input offers in the body under the name
// POST /chat/completions declares (ee/lib/api/chat.rb), the file it is asked
// about with each of its parts.
func TestAskChat_EveryAttribute_IsSentUnderGitLabsName(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, `"Use git rebase -i."`, "")
	project, clean := int64(1), false
	if _, err := AskChat(t.Context(), client, ChatCompletionInput{
		Content: "Explain this", ResourceType: "commit", ResourceID: "abc123", ProjectID: &project,
		AdditionalContext: []ChatContextInput{{Category: "file", ID: "a.go", Content: "package a", Metadata: map[string]any{"lang": "go"}}},
		CurrentFile: &ChatFileInput{
			FileName: "a.go", ContentAboveCursor: "package a", ContentBelowCursor: "func b() {}", SelectedText: "package",
		},
		ClientSubscriptionID: "sub-1", RefererURL: "https://gitlab.example.com/g/p/-/blob/main/a.go", WithCleanHistory: &clean,
	}); err != nil {
		t.Fatalf("AskChat() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, chatRoute)
	assertBodyKeys(t, got,
		"content", "resource_type", "resource_id", "project_id", "additional_context", "current_file",
		"client_subscription_id", "referer_url", "with_clean_history")
	var file map[string]string
	if err := json.Unmarshal(got.body["current_file"], &file); err != nil || len(file) != 4 ||
		file["file_name"] != "a.go" || file["content_above_cursor"] != "package a" ||
		file["content_below_cursor"] != "func b() {}" || file["selected_text"] != "package" {
		t.Errorf("current_file = %s, want its four parts under GitLab's names", got.body["current_file"])
	}
	var elements []map[string]any
	if err := json.Unmarshal(got.body["additional_context"], &elements); err != nil || len(elements) != 1 || len(elements[0]) != 4 {
		t.Errorf("additional_context = %s, want one element with category, id, content and metadata", got.body["additional_context"])
	}
}

// TestAskChat_Refusals asserts the refusals made before a request and
// GitLab's 404 behind the feature flag.
func TestAskChat_Refusals(t *testing.T) {
	client, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Not Found"}`, "")
	project := int64(1)
	cases := map[string]struct {
		in   ChatCompletionInput
		want string
	}{
		"no content":         {in: ChatCompletionInput{}, want: "content"},
		"incomplete context": {in: ChatCompletionInput{Content: "q", AdditionalContext: []ChatContextInput{{Category: "file"}}}, want: "additional_context"},
		"context without a category": {
			in:   ChatCompletionInput{Content: "q", AdditionalContext: []ChatContextInput{{ID: "a.go", Content: "package a"}}},
			want: "additional_context",
		},
		"context without content": {
			in:   ChatCompletionInput{Content: "q", AdditionalContext: []ChatContextInput{{Category: "file", ID: "a.go"}}},
			want: "additional_context",
		},
		"commit no project": {in: ChatCompletionInput{Content: "q", ResourceType: "commit", ResourceID: "abc"}, want: "project_id"},
		"flag off":          {in: ChatCompletionInput{Content: "q", ResourceType: "commit", ResourceID: "abc", ProjectID: &project}, want: "access_rest_chat"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := AskChat(t.Context(), client, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("AskChat() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
	forbidden, _ := recordingClient(t, http.StatusForbidden, `{"message":"403 Forbidden"}`, "")
	if _, err := AskChat(t.Context(), forbidden, ChatCompletionInput{Content: "q"}); err == nil || !strings.Contains(err.Error(), "Duo seat") {
		t.Errorf("AskChat() error = %v, want the availability hint", err)
	}
	server, _ := recordingClient(t, http.StatusInternalServerError, `{"message":"boom"}`, "")
	if _, err := AskChat(t.Context(), server, ChatCompletionInput{Content: "q"}); err == nil {
		t.Error("AskChat() error = nil, want the server error")
	}
}

// TestGenerateGitCommand_ReadsEveryCandidate asserts the prompt is posted
// and every candidate of every prediction comes back, and that no
// prediction is an empty list.
func TestGenerateGitCommand_ReadsEveryCandidate(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, `{"predictions":[{"candidates":[{"content":"git reset --soft HEAD~3"}]}]}`, "")
	out, err := GenerateGitCommand(t.Context(), client, GitCommandInput{Prompt: "squash my last three commits"})
	if err != nil {
		t.Fatalf("GenerateGitCommand() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, gitCommandRoute)
	assertBodyKeys(t, got, "prompt")
	if !reflect.DeepEqual(out.Candidates, []string{"git reset --soft HEAD~3"}) {
		t.Errorf("Candidates = %v, want the one command", out.Candidates)
	}
	empty, _ := recordingClient(t, http.StatusCreated, `null`, "")
	if out, err = GenerateGitCommand(t.Context(), empty, GitCommandInput{Prompt: "x"}); err != nil || out.Candidates == nil || len(out.Candidates) != 0 {
		t.Errorf("GenerateGitCommand() = %+v, %v, want an empty list", out, err)
	}
}

// TestGenerateGitCommand_Refusals asserts the prompt checks and the hints of
// GitLab's 400 and 403.
func TestGenerateGitCommand_Refusals(t *testing.T) {
	client, _ := recordingClient(t, http.StatusBadRequest, `{"message":"400 Bad request"}`, "")
	cases := map[string]struct {
		prompt string
		want   string
	}{
		"empty":    {prompt: "", want: "prompt"},
		"too long": {prompt: strings.Repeat("a", 300), want: "300"},
		"refused":  {prompt: "ok", want: "AI gateway"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := GenerateGitCommand(t.Context(), client, GitCommandInput{Prompt: tc.prompt})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("GenerateGitCommand() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
	for name, status := range map[string]int{"forbidden": http.StatusForbidden, "server": http.StatusInternalServerError} {
		t.Run(name, func(t *testing.T) {
			c, _ := recordingClient(t, status, `{"message":"no"}`, "")
			if _, err := GenerateGitCommand(t.Context(), c, GitCommandInput{Prompt: "ok"}); err == nil {
				t.Error("GenerateGitCommand() error = nil, want it refused")
			}
		})
	}
}

// TestGenerateCodeCompletion_DecodesTheChoices asserts the body and the
// completion the AI gateway answered.
func TestGenerateCodeCompletion_DecodesTheChoices(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, completionAnswerBody, "")
	out, err := GenerateCodeCompletion(t.Context(), client, CodeCompletionInput{
		CurrentFile: CompletionFileInput{FileName: "add.go", ContentAboveCursor: "func add(a, b int) int {"},
		Intent:      "completion",
		Context:     []CompletionContextInput{{Type: "snippet", Name: "sub", Content: "func sub() {}"}},
	})
	if err != nil {
		t.Fatalf("GenerateCodeCompletion() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, completionsRoute)
	assertBodyKeys(t, got, "current_file", "intent", "context")
	want := []CompletionChoiceOutput{{Text: "return a + b", Index: 0, FinishReason: "length"}}
	if out.ID != "id" || out.Created != 1688557841 || out.Model["name"] != "code-gecko" || !reflect.DeepEqual(out.Choices, want) {
		t.Errorf("GenerateCodeCompletion() = %+v, want the completion decoded", out)
	}
}

// TestGenerateCodeCompletion_EveryAttribute_IsSentUnderGitLabsName asserts
// that a completion request sets every attribute the input offers in the
// body under the name POST /code_suggestions/completions declares
// (ee/lib/api/code_suggestions.rb), each part of the file and of a context
// element included.
func TestGenerateCodeCompletion_EveryAttribute_IsSentUnderGitLabsName(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, completionAnswerBody, "")
	stream := false
	if _, err := GenerateCodeCompletion(t.Context(), client, CodeCompletionInput{
		CurrentFile:     CompletionFileInput{FileName: "add.go", ContentAboveCursor: "// add two ints\n", ContentBelowCursor: "\n"},
		Intent:          "generation",
		GenerationType:  "comment",
		UserInstruction: "Write the function the comment describes",
		ProjectPath:     "g/p",
		Context:         []CompletionContextInput{{Type: "file", Name: "sub.go", Content: "func sub() {}"}},
		Stream:          &stream,
	}); err != nil {
		t.Fatalf("GenerateCodeCompletion() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, completionsRoute)
	assertBodyKeys(t, got, "current_file", "intent", "generation_type", "user_instruction", "project_path", "context", "stream")
	var file map[string]string
	if err := json.Unmarshal(got.body["current_file"], &file); err != nil || len(file) != 3 || file["content_below_cursor"] != "\n" {
		t.Errorf("current_file = %s, want file_name, content_above_cursor and content_below_cursor", got.body["current_file"])
	}
	var elements []map[string]string
	if err := json.Unmarshal(got.body["context"], &elements); err != nil || len(elements) != 1 ||
		elements[0]["type"] != "file" || elements[0]["name"] != "sub.go" || elements[0]["content"] != "func sub() {}" {
		t.Errorf("context = %s, want one element with type, name and content", got.body["context"])
	}
}

// TestGenerateCodeCompletion_StreamedAnswerIsKeptAsText asserts that an
// answer that is not one JSON document comes back as the text received.
func TestGenerateCodeCompletion_StreamedAnswerIsKeptAsText(t *testing.T) {
	client, _ := recordingClient(t, http.StatusOK, "data: return\n\ndata: a + b\n", "text/event-stream")
	stream := true
	out, err := GenerateCodeCompletion(t.Context(), client, CodeCompletionInput{
		CurrentFile: CompletionFileInput{FileName: "add.go", ContentAboveCursor: "x"}, Stream: &stream,
	})
	if err != nil {
		t.Fatalf("GenerateCodeCompletion() error: %v", err)
	}
	if !strings.Contains(out.Streamed, "a + b") || out.Choices == nil {
		t.Errorf("GenerateCodeCompletion() = %+v, want the streamed text and an empty choice list", out)
	}
}

// TestGenerateCodeCompletion_Refusals asserts the checks made before a
// request and the hints of GitLab's 400 and 403.
func TestGenerateCodeCompletion_Refusals(t *testing.T) {
	file := CompletionFileInput{FileName: "a.go", ContentAboveCursor: "x"}
	cases := map[string]struct {
		in     CodeCompletionInput
		status int
		want   string
	}{
		"no file":            {in: CodeCompletionInput{}, status: http.StatusOK, want: "current_file"},
		"nothing above":      {in: CodeCompletionInput{CurrentFile: CompletionFileInput{FileName: "a.go", ContentBelowCursor: "x"}}, status: http.StatusOK, want: "current_file"},
		"short context":      {in: CodeCompletionInput{CurrentFile: file, Context: []CompletionContextInput{{Type: "file"}}}, status: http.StatusOK, want: "context element"},
		"context no type":    {in: CodeCompletionInput{CurrentFile: file, Context: []CompletionContextInput{{Name: "b.go", Content: "x"}}}, status: http.StatusOK, want: "context element"},
		"context no content": {in: CodeCompletionInput{CurrentFile: file, Context: []CompletionContextInput{{Type: "file", Name: "b.go"}}}, status: http.StatusOK, want: "context element"},
		"bad request":        {in: CodeCompletionInput{CurrentFile: file}, status: http.StatusBadRequest, want: "file_name"},
		"forbidden":          {in: CodeCompletionInput{CurrentFile: file}, status: http.StatusForbidden, want: "Duo seat"},
		"server":             {in: CodeCompletionInput{CurrentFile: file}, status: http.StatusInternalServerError, want: "generate code completion"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			client, _ := recordingClient(t, tc.status, `{"message":"no"}`, "")
			_, err := GenerateCodeCompletion(t.Context(), client, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("GenerateCodeCompletion() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestCheckCodeSuggestions_ReadsTheStatusAsTheAnswer asserts that 200 is
// enabled, 403 is disabled with the reason, and 404 and any other status are
// errors, the project path sent in the body.
func TestCheckCodeSuggestions_ReadsTheStatusAsTheAnswer(t *testing.T) {
	cases := map[string]struct {
		status  int
		enabled bool
		wantErr string
	}{
		"enabled":   {status: http.StatusOK, enabled: true},
		"disabled":  {status: http.StatusForbidden},
		"not found": {status: http.StatusNotFound, wantErr: "group/project"},
		"server":    {status: http.StatusInternalServerError, wantErr: "check Code Suggestions"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			client, got := recordingClient(t, tc.status, `{}`, "")
			out, err := CheckCodeSuggestions(t.Context(), client, CodeSuggestionsEnabledInput{ProjectPath: "g/p"})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("CheckCodeSuggestions() error = %v, want it to say %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckCodeSuggestions() error: %v", err)
			}
			assertSent(t, got, http.MethodPost, suggestionsOnRoute)
			assertBodyKeys(t, got, "project_path")
			if out.Enabled != tc.enabled || out.ProjectPath != "g/p" || (!tc.enabled && out.Reason == "") {
				t.Errorf("CheckCodeSuggestions() = %+v, want enabled %v with a reason when off", out, tc.enabled)
			}
		})
	}
	client, _ := recordingClient(t, http.StatusOK, `{}`, "")
	if _, err := CheckCodeSuggestions(t.Context(), client, CodeSuggestionsEnabledInput{}); err == nil {
		t.Error("CheckCodeSuggestions() without project_path error = nil, want it refused")
	}
}
