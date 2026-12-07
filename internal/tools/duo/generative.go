// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"unicode/utf8"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes that ask GitLab Duo for text: a Chat answer (ee/lib/api/chat.rb),
// a Git command (ee/lib/api/ai/llm/git_command.rb), and code completions and
// whether Code Suggestions is on (ee/lib/api/code_suggestions.rb).
const (
	chatCompletionsPath        = "chat/completions"
	gitCommandPath             = "ai/llm/git_command"
	codeCompletionsPath        = "code_suggestions/completions"
	codeSuggestionsEnabledPath = "code_suggestions/enabled"
)

// The operations the generative errors name, and the refusals made before a
// request.
const (
	opChatCompletion         = "ask GitLab Duo Chat"
	opGitCommand             = "generate Git command"
	opCodeCompletion         = "generate code completion"
	opCodeSuggestionsEnabled = "check Code Suggestions"
	paramContent             = "content"
	paramPrompt              = "prompt"
	paramProjectPath         = "project_path"
	gitCommandPromptLimit    = 300
	errGitCommandPromptLong  = "prompt must be shorter than 300 characters, the most GitLab hands the model"
	errCompletionNeedsFile   = "current_file needs file_name and content_above_cursor"
	errChatContextIncomplete = "every additional_context element needs a category, an id and a content"
	errCompletionContext     = "every context element needs a type, a name and a content"
	errChatCommitProject     = "resource_type commit needs project_id: GitLab finds the commit by its SHA within that project"
)

// The hints a refusal of the generative routes carries.
const (
	hintChatNotFound       = "GitLab answers 404 while the access_rest_chat feature flag is off (on GitLab.com the API is for GitLab team members only) and for a resource the caller cannot read or Duo Chat cannot use: check the flag, resource_type and resource_id"
	hintGenerativeRefused  = "GitLab Duo needs a Premium or Ultimate instance connected to the AI gateway, GitLab Duo on for the namespace and a Duo seat or Duo Core access for the caller"
	hintGitCommandRejected = "GitLab refused the prompt or the AI gateway could not answer it: keep the prompt under 300 characters, and check that the instance reaches the AI gateway and the caller may use the Git command helper"
	hintCompletionRejected = "GitLab refused the request: current_file needs file_name (at most 255 characters) and content_above_cursor, intent is completion or generation, and each context element is a file or a snippet with a name and a content"
	hintCodeSuggestionsOff = "GitLab answered 403: Code Suggestions is off for the project or its group (the project's GitLab Duo setting), or the caller may not use it"
	hintProjectPathUnknown = "GitLab answers 404 for an empty project_path and for a project it does not find: pass the full path, such as group/project"
)

// ChatContextInput is one element of a Chat question's additional context.
type ChatContextInput struct {
	Category string         `json:"category"           jsonschema:"Category of the context element, such as file, merge_request, issue or snippet,required"`
	ID       string         `json:"id"                 jsonschema:"ID of the context element,required"`
	Content  string         `json:"content"            jsonschema:"Content of the context element,required"`
	Metadata map[string]any `json:"metadata,omitempty" jsonschema:"Optional metadata of the context element, which depends on its category" secret:"names"`
}

// ChatFileInput is the file a Chat question is asked about.
type ChatFileInput struct {
	FileName           string `json:"file_name,omitempty"            jsonschema:"Name of the current file"`
	ContentAboveCursor string `json:"content_above_cursor,omitempty" jsonschema:"Content above the cursor"`
	ContentBelowCursor string `json:"content_below_cursor,omitempty" jsonschema:"Content below the cursor"`
	SelectedText       string `json:"selected_text,omitempty"        jsonschema:"Content the user selected"`
}

// ChatCompletionInput is a question for GitLab Duo Chat
// (POST /chat/completions).
type ChatCompletionInput struct {
	Content              string               `json:"content"                          jsonschema:"Question sent to Duo Chat,required"`
	ResourceType         string               `json:"resource_type,omitempty"          jsonschema:"Type of the resource the question is about"`
	ResourceID           toolutil.StringOrInt `json:"resource_id,omitempty"            jsonschema:"ID of the resource: a numeric ID, or a commit SHA for resource_type commit"`
	ProjectID            *int64               `json:"project_id,omitempty"             jsonschema:"ID of the project. Required when resource_type is commit"`
	AdditionalContext    []ChatContextInput   `json:"additional_context,omitempty"     jsonschema:"Additional context passed to the question"`
	CurrentFile          *ChatFileInput       `json:"current_file,omitempty"           jsonschema:"The file the question is asked about"`
	ClientSubscriptionID string               `json:"client_subscription_id,omitempty" jsonschema:"Client subscription ID"`
	RefererURL           string               `json:"referer_url,omitempty"            jsonschema:"Referer URL of the question"`
	WithCleanHistory     *bool                `json:"with_clean_history,omitempty"     jsonschema:"When true, resets the Chat history before and after the question"`
}

// GitCommandInput is a description in natural language of what a Git
// command should do.
type GitCommandInput struct {
	Prompt string `json:"prompt" jsonschema:"What the Git commands should do, in natural language, shorter than 300 characters,required"`
}

// CompletionFileInput is the file code completions are generated for.
type CompletionFileInput struct {
	FileName           string `json:"file_name"                      jsonschema:"Name of the current file, at most 255 characters,required"`
	ContentAboveCursor string `json:"content_above_cursor"           jsonschema:"Content of the file above the cursor,required"`
	ContentBelowCursor string `json:"content_below_cursor,omitempty" jsonschema:"Content of the file below the cursor"`
}

// CompletionContextInput is one file or snippet given as context to a
// completion.
type CompletionContextInput struct {
	Type    string `json:"type"    jsonschema:"Type of the context part: file or snippet,required"`
	Name    string `json:"name"    jsonschema:"Name of the file or the code snippet,required"`
	Content string `json:"content" jsonschema:"Body of the file or the function,required"`
}

// CodeCompletionInput asks Code Suggestions for completions
// (POST /code_suggestions/completions).
type CodeCompletionInput struct {
	CurrentFile     CompletionFileInput      `json:"current_file"               jsonschema:"The file suggestions are generated for,required"`
	Intent          string                   `json:"intent,omitempty"           jsonschema:"Intent of the request: completion of the code at the cursor, or generation from a comment or an instruction"`
	GenerationType  string                   `json:"generation_type,omitempty"  jsonschema:"Type of the event that triggered a generation request, such as comment, empty_function or small_file"`
	UserInstruction string                   `json:"user_instruction,omitempty" jsonschema:"The user's instruction for Code Suggestions"`
	ProjectPath     string                   `json:"project_path,omitempty"     jsonschema:"Full path of the project the file belongs to"`
	Context         []CompletionContextInput `json:"context,omitempty"          jsonschema:"Additional files or snippets to use as context"`
	Stream          *bool                    `json:"stream,omitempty"           jsonschema:"When true, GitLab streams the answer in chunks, which this action returns as the text it received"`
}

// CodeSuggestionsEnabledInput names the project whose Code Suggestions
// setting is checked.
type CodeSuggestionsEnabledInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project, such as group/project,required"`
}

// ChatCompletionOutput is Duo Chat's answer.
type ChatCompletionOutput struct {
	toolutil.HintableOutput
	Response string `json:"response"`
}

// GitCommandOutput is the Git commands Duo generated, one candidate each.
type GitCommandOutput struct {
	toolutil.HintableOutput
	Prompt     string   `json:"prompt"`
	Candidates []string `json:"candidates"`
}

// CompletionChoiceOutput is one completion Code Suggestions offers.
type CompletionChoiceOutput struct {
	Text         string `json:"text"`
	Index        int64  `json:"index"`
	FinishReason string `json:"finish_reason,omitempty"`
}

// CodeCompletionOutput is what Code Suggestions answered: the completions
// and the model that wrote them, or, for a streamed answer, the text as it
// arrived.
type CodeCompletionOutput struct {
	toolutil.HintableOutput
	ID       string                   `json:"id,omitempty"`
	Object   string                   `json:"object,omitempty"`
	Created  int64                    `json:"created,omitempty"`
	Model    map[string]any           `json:"model,omitempty"`
	Choices  []CompletionChoiceOutput `json:"choices"`
	Streamed string                   `json:"streamed,omitempty"`
}

// CodeSuggestionsEnabledOutput says whether Code Suggestions is on for a
// project.
type CodeSuggestionsEnabledOutput struct {
	toolutil.HintableOutput
	ProjectPath string `json:"project_path"`
	Enabled     bool   `json:"enabled"`
	Reason      string `json:"reason,omitempty"`
}

// projectPathBody is the body of the Code Suggestions check.
type projectPathBody struct {
	ProjectPath string `json:"project_path"`
}

// gitCommandResponse decodes the predictions GitLab wraps the AI gateway's
// answer in.
type gitCommandResponse struct {
	Predictions []struct {
		Candidates []struct {
			Content string `json:"content"`
		} `json:"candidates"`
	} `json:"predictions"`
}

// completionResponse decodes the AI gateway's completion answer, which
// Workhorse passes on unchanged.
type completionResponse struct {
	ID      string                   `json:"id"`
	Object  string                   `json:"object"`
	Created int64                    `json:"created"`
	Model   map[string]any           `json:"model"`
	Choices []CompletionChoiceOutput `json:"choices"`
}

// AskChat asks GitLab Duo Chat a question, through POST /chat/completions.
func AskChat(ctx context.Context, client *gitlabclient.Client, in ChatCompletionInput) (ChatCompletionOutput, error) {
	if in.Content == "" {
		return ChatCompletionOutput{}, toolutil.ErrRequiredString(opChatCompletion, paramContent)
	}
	for _, c := range in.AdditionalContext {
		if c.Category == "" || c.ID == "" || c.Content == "" {
			return ChatCompletionOutput{}, fmt.Errorf("%s: %s", opChatCompletion, errChatContextIncomplete)
		}
	}
	if in.ResourceType == "commit" && in.ProjectID == nil {
		return ChatCompletionOutput{}, fmt.Errorf("%s: %s", opChatCompletion, errChatCommitProject)
	}
	var raw json.RawMessage
	if _, err := send(ctx, client, call{opChatCompletion, chatError}, http.MethodPost, chatCompletionsPath, in, &raw); err != nil {
		return ChatCompletionOutput{}, err
	}
	return ChatCompletionOutput{Response: answerText(raw)}, nil
}

// GenerateGitCommand asks GitLab Duo for the Git commands a description in
// natural language stands for, through POST /ai/llm/git_command.
func GenerateGitCommand(ctx context.Context, client *gitlabclient.Client, in GitCommandInput) (GitCommandOutput, error) {
	if in.Prompt == "" {
		return GitCommandOutput{}, toolutil.ErrRequiredString(opGitCommand, paramPrompt)
	}
	if utf8.RuneCountInString(in.Prompt) >= gitCommandPromptLimit {
		return GitCommandOutput{}, fmt.Errorf("%s: %s", opGitCommand, errGitCommandPromptLong)
	}
	var resp gitCommandResponse
	if _, err := send(ctx, client, call{opGitCommand, gitCommandError}, http.MethodPost, gitCommandPath, in, &resp); err != nil {
		return GitCommandOutput{}, err
	}
	out := GitCommandOutput{Prompt: in.Prompt, Candidates: []string{}}
	for _, p := range resp.Predictions {
		for _, c := range p.Candidates {
			out.Candidates = append(out.Candidates, c.Content)
		}
	}
	return out, nil
}

// GenerateCodeCompletion asks Code Suggestions for completions of a file,
// through POST /code_suggestions/completions, which Workhorse forwards to
// the AI gateway.
func GenerateCodeCompletion(ctx context.Context, client *gitlabclient.Client, in CodeCompletionInput) (CodeCompletionOutput, error) {
	if in.CurrentFile.FileName == "" || in.CurrentFile.ContentAboveCursor == "" {
		return CodeCompletionOutput{}, fmt.Errorf("%s: %s", opCodeCompletion, errCompletionNeedsFile)
	}
	for _, c := range in.Context {
		if c.Type == "" || c.Name == "" || c.Content == "" {
			return CodeCompletionOutput{}, fmt.Errorf("%s: %s", opCodeCompletion, errCompletionContext)
		}
	}
	data, _, err := sendRaw(ctx, client, call{opCodeCompletion, completionError}, http.MethodPost, codeCompletionsPath, in)
	if err != nil {
		return CodeCompletionOutput{}, err
	}
	resp, decoded := decodeCompletion(data)
	if !decoded {
		return CodeCompletionOutput{Choices: []CompletionChoiceOutput{}, Streamed: string(data)}, nil
	}
	return CodeCompletionOutput{
		ID: resp.ID, Object: resp.Object, Created: resp.Created, Model: resp.Model, Choices: nonNil(resp.Choices),
	}, nil
}

// decodeCompletion reads the AI gateway's completion document, and reports
// whether the body was one: a streamed answer is a series of events, which
// the caller keeps as the text it is.
func decodeCompletion(data []byte) (completionResponse, bool) {
	var resp completionResponse
	return resp, json.Unmarshal(data, &resp) == nil
}

// CheckCodeSuggestions says whether Code Suggestions is on for a project,
// through POST /code_suggestions/enabled, which answers 200 when it is and
// 403 when the project or its group turned it off.
func CheckCodeSuggestions(ctx context.Context, client *gitlabclient.Client, in CodeSuggestionsEnabledInput) (CodeSuggestionsEnabledOutput, error) {
	if in.ProjectPath == "" {
		return CodeSuggestionsEnabledOutput{}, toolutil.ErrRequiredString(opCodeSuggestionsEnabled, paramProjectPath)
	}
	_, err := send(ctx, client, call{opCodeSuggestionsEnabled, passThrough}, http.MethodPost, codeSuggestionsEnabledPath, projectPathBody(in), nil)
	switch {
	case err == nil:
		return CodeSuggestionsEnabledOutput{ProjectPath: in.ProjectPath, Enabled: true}, nil
	case toolutil.IsPermissionRefusal(err):
		return CodeSuggestionsEnabledOutput{ProjectPath: in.ProjectPath, Reason: hintCodeSuggestionsOff}, nil
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return CodeSuggestionsEnabledOutput{}, toolutil.WrapErrWithHint(opCodeSuggestionsEnabled, err, hintProjectPathUnknown)
	default:
		return CodeSuggestionsEnabledOutput{}, toolutil.WrapErr(opCodeSuggestionsEnabled, err)
	}
}

// passThrough hands the error back unwrapped, for a caller that tells the
// answers apart itself.
func passThrough(_ string, err error) error { return err }

// answerText reads Chat's answer, which GitLab presents as a JSON string; any
// other document is kept as the JSON it is.
func answerText(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	return string(raw)
}

// chatError names what the caller can do about a refusal of Duo Chat.
func chatError(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintChatNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintGenerativeRefused)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// gitCommandError names what the caller can do about a refusal of the Git
// command helper, which answers 400 for whatever the service refused.
func gitCommandError(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintGitCommandRejected)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintGenerativeRefused)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// completionError names what the caller can do about a refusal of Code
// Suggestions.
func completionError(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintCompletionRejected)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintGenerativeRefused)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}
