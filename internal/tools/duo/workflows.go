// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the Duo Agent Platform's flows a caller drives
// (ee/lib/api/ai/duo_workflows/workflows.rb, doc/api/duo_agent_platform_flows.md).
// A workflow is named by its numeric ID, written as %d.
const (
	workflowsPath         = "ai/duo_workflows/workflows"
	workflowRestartFormat = "ai/duo_workflows/workflows/%d/restart"
	workflowResumeFormat  = "ai/duo_workflows/workflows/%d/resume"
	workflowTraceFormat   = "ai/duo_workflows/workflows/%d/trace.jsonl"
	workflowToolsPath     = "ai/duo_workflows/list_tools"
	agentPrivilegesPath   = "ai/duo_workflows/workflows/agent_privileges"
	sessionFilesFormat    = "ai/duo_workflows/workflows/%d/session_files"
	sessionFileFormat     = "ai/duo_workflows/workflows/%d/session_files/%d"
	sessionFileRawFormat  = "ai/duo_workflows/workflows/%d/session_files/%d/raw"
)

// The operations the workflow errors name.
const (
	opCreateWorkflow           = "create Duo workflow"
	opRestartWorkflow          = "restart Duo workflow"
	opResumeWorkflow           = "resume Duo workflow"
	opTraceWorkflow            = "read Duo workflow trace"
	opListWorkflowTools        = "list Duo Agent Platform tools"
	opListAgentPrivileges      = "list Duo agent privileges"
	opUploadSessionFile        = "upload Duo session file"
	opGetSessionFile           = "get Duo session file"
	opDownloadSessionFile      = "download Duo session file"
	paramWorkflowID            = "workflow_id"
	paramFileID                = "file_id"
	errWorkflowNoteableProject = "issue_id and merge_request_id need project_id: they are the item's IID within that project"
	errWorkflowPreApproved     = "pre_approved_agent_privileges must be a subset of agent_privileges"
	errResumeNeedsApproval     = "human_approval is required: true approves resuming the workflow, false declines it"
	errTraceLineNotJSON        = "trace line %d is not a JSON object"
)

// The hints a refusal of the Duo Agent Platform carries.
const (
	hintWorkflowNotFound = "GitLab answers 404 for a workflow that does not exist or is not the caller's, and for the Duo Agent Platform while GitLab Duo is off for the instance or the namespace: check workflow_id (duo.workflow_create answers it as id), then that GitLab Duo is on"
	hintWorkflowRefused  = "the Duo Agent Platform needs a Premium or Ultimate instance with GitLab Duo on for the namespace, a Duo seat or Duo Core access for the caller and the Developer role on the project; GitLab.com also asks for identity verification and a default Duo namespace. A restart takes only a project workflow that failed or was stopped"
	hintWorkflowInvalid  = "GitLab refused the flow: workflow_definition names a flow this instance offers (or ai_catalog_item_consumer_id one the project enables), environment is one of ide, web, chat_partial, chat or ambient, and callback_hook_id names a webhook with Duo flow callbacks turned on in the project, the namespace or an ancestor group, behind the duo_flow_callback_hooks feature flag"
	hintWorkflowConflict = "GitLab is already restarting this workflow, or resolving the same vulnerability in another session: wait for it and read the trace"
	hintTraceTooLarge    = "the trace exceeds what one MCP response carries; ask for one thread with thread:\"latest\" or a thread ID"
	hintSessionFileGone  = "GitLab answers 404 for a session file that is not the workflow's, for a workflow without session file uploads, and for the raw download while the duo_workflow_session_file_persistent_uploads feature flag is off: check file_id against the upload's answer, or read the file with duo.workflow_session_file_get"
)

// ContextInput is one element of a flow's additional context, as GitLab
// spells its keys.
type ContextInput struct {
	Category string `json:"Category" jsonschema:"Category of the context detail,required"`
	Content  string `json:"Content"  jsonschema:"Content of the context detail, a JSON document serialized as a string,required"`
}

// WorkflowCreateInput is what a new flow is made of
// (POST /ai/duo_workflows/workflows). Every attribute is optional.
type WorkflowCreateInput struct {
	Goal                       string               `json:"goal,omitempty"                          jsonschema:"Description of the task for the agent to complete, for example Fix the failing pipeline"`
	ProjectID                  toolutil.StringOrInt `json:"project_id,omitempty"                    jsonschema:"ID or path of the project to associate the flow with"`
	NamespaceID                toolutil.StringOrInt `json:"namespace_id,omitempty"                  jsonschema:"ID or path of the namespace to associate the flow with"`
	WorkflowDefinition         string               `json:"workflow_definition,omitempty"           jsonschema:"Flow type identifier, for example developer/v1. Not with ai_catalog_item_consumer_id, which takes precedence"`
	AICatalogItemConsumerID    *int64               `json:"ai_catalog_item_consumer_id,omitempty"   jsonschema:"ID of the AI Catalog item consumer that configures which catalog item to run. Needs project_id"`
	AICatalogItemVersionID     *int64               `json:"ai_catalog_item_version_id,omitempty"    jsonschema:"ID of the AI Catalog item version that sourced the flow configuration"`
	StartWorkflow              *bool                `json:"start_workflow,omitempty"                jsonschema:"When true, starts the flow right after creating it"`
	AgentPrivileges            []int64              `json:"agent_privileges,omitempty"              jsonschema:"Privilege IDs the agent may use, from duo.workflow_agent_privilege_list. Left out: the privileges the namespace's governance rules allow, or GitLab's defaults. An empty list grants none, and needs an empty pre_approved_agent_privileges beside it"`
	PreApprovedAgentPrivileges []int64              `json:"pre_approved_agent_privileges,omitempty" jsonschema:"Privilege IDs the agent may use without asking for approval, a subset of agent_privileges. Left out: GitLab pre-approves its own choice of them. An empty list beside agent_privileges makes the agent ask for each"`
	AllowAgentToRequestUser    *bool                `json:"allow_agent_to_request_user,omitempty"   jsonschema:"When true (GitLab's default), the agent may pause to ask the user questions. When false it runs to completion without input"`
	AdditionalContext          []ContextInput       `json:"additional_context,omitempty"            jsonschema:"Additional context for the flow, each element with a Category and a Content"`
	IssueID                    *int64               `json:"issue_id,omitempty"                      jsonschema:"IID of the issue to associate the flow with. Needs project_id"`
	MergeRequestID             *int64               `json:"merge_request_id,omitempty"              jsonschema:"IID of the merge request to associate the flow with. Needs project_id"`
	SourceBranch               string               `json:"source_branch,omitempty"                 jsonschema:"Source branch of the CI pipeline the flow runs in. GitLab defaults to the branch the goal names or the default branch"`
	Image                      string               `json:"image,omitempty"                         jsonschema:"Container image the flow runs in when it runs in a CI pipeline"`
	Environment                string               `json:"environment,omitempty"                   jsonschema:"Execution environment of the flow"`
	Source                     string               `json:"source,omitempty"                        jsonschema:"Where the session was triggered from: a GitLab feature or a client surface. GitLab records what the caller says"`
	CallbackHookID             *int64               `json:"callback_hook_id,omitempty"              jsonschema:"ID of a webhook with Duo flow callbacks turned on, which GitLab sends the flow's lifecycle events to"`
	ClientReference            string               `json:"client_reference,omitempty"              jsonschema:"Opaque string, at most 255 characters, echoed back in every callback payload. No effect without callback_hook_id"`
}

// WorkflowRestartInput names the workflow to restart.
type WorkflowRestartInput struct {
	WorkflowID int64 `json:"workflow_id" jsonschema:"ID of the failed or stopped workflow to restart,required"`
}

// WorkflowResumeInput names a paused workflow and the human decision on it.
type WorkflowResumeInput struct {
	WorkflowID    int64  `json:"workflow_id"             jsonschema:"ID of the paused workflow to resume,required"`
	HumanApproval *bool  `json:"human_approval"          jsonschema:"True approves resuming the workflow, false declines it,required"`
	HumanMessage  string `json:"human_message,omitempty" jsonschema:"Message accompanying the decision, which the agent reads"`
}

// WorkflowTraceInput names the workflow whose trace is read.
type WorkflowTraceInput struct {
	WorkflowID int64  `json:"workflow_id"      jsonschema:"ID of the workflow,required"`
	Full       *bool  `json:"full,omitempty"   jsonschema:"When true, includes internal channels such as the conversation history and the handover. Only the workflow's owner may ask"`
	Thread     string `json:"thread,omitempty" jsonschema:"Thread to return: latest for the most recent one, or a thread ID. Left out, the trace covers every thread"`
}

// WorkflowToolListInput takes the flow whose tools are listed.
type WorkflowToolListInput struct {
	WorkflowDefinition string `json:"workflow_definition,omitempty" jsonschema:"Flow type identifier whose tools are listed, for example software_developer"`
}

// AgentPrivilegeListInput takes nothing: the privileges are the same for
// every caller.
type AgentPrivilegeListInput struct{}

// SessionFileUploadInput names the workflow and the image to attach to it.
// Exactly one of FilePathLocal or ContentBase64 is given.
type SessionFileUploadInput struct {
	WorkflowID    int64  `json:"workflow_id"              jsonschema:"ID of the workflow the image is attached to,required"`
	FilePathLocal string `json:"file_path,omitempty"      jsonschema:"Absolute path to a local image file on the MCP server filesystem. Alternative to content_base64. Only one of file_path or content_base64 should be provided."`
	ContentBase64 string `json:"content_base64,omitempty" jsonschema:"Base64-encoded image content. Only one of file_path or content_base64 should be provided."`
	Filename      string `json:"filename"                 jsonschema:"Name the uploaded image is stored under,required"`
}

// SessionFileGetInput names one file of a workflow.
type SessionFileGetInput struct {
	WorkflowID int64 `json:"workflow_id" jsonschema:"ID of the workflow,required"`
	FileID     int64 `json:"file_id"     jsonschema:"ID of the session file,required"`
}

// SessionFileDownloadInput names one file of a workflow.
type SessionFileDownloadInput = SessionFileGetInput

// WorkloadOutput is what GitLab says of the workload a flow runs in.
type WorkloadOutput struct {
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
}

// WorkflowOutput is one flow, as API::Entities::Ai::DuoWorkflows::Workflow
// renders it.
type WorkflowOutput struct {
	toolutil.HintableOutput
	ID                              int64           `json:"id"`
	WebURL                          string          `json:"web_url,omitempty"`
	ProjectID                       *int64          `json:"project_id,omitempty"`
	NamespaceID                     *int64          `json:"namespace_id,omitempty"`
	ServiceAccountID                *int64          `json:"service_account_id,omitempty"`
	AgentPrivileges                 []int64         `json:"agent_privileges"`
	AgentPrivilegesNames            []string        `json:"agent_privileges_names"`
	PreApprovedAgentPrivileges      []int64         `json:"pre_approved_agent_privileges"`
	PreApprovedAgentPrivilegesNames []string        `json:"pre_approved_agent_privileges_names"`
	WorkflowDefinition              string          `json:"workflow_definition,omitempty"`
	Status                          string          `json:"status,omitempty"`
	Summary                         string          `json:"summary,omitempty"`
	Title                           string          `json:"title,omitempty"`
	AllowAgentToRequestUser         bool            `json:"allow_agent_to_request_user"`
	Image                           string          `json:"image,omitempty"`
	Environment                     string          `json:"environment,omitempty"`
	AICatalogItemVersionID          *int64          `json:"ai_catalog_item_version_id,omitempty"`
	Workload                        *WorkloadOutput `json:"workload,omitempty"`
	MCPEnabled                      bool            `json:"mcp_enabled"`
	IncrementalCheckpointsEnabled   bool            `json:"incremental_checkpoints_enabled"`
	GitLabURL                       string          `json:"gitlab_url,omitempty"`
}

// TraceEntryOutput is one line of a workflow trace: its channel and the
// other keys of the line.
type TraceEntryOutput struct {
	Channel string         `json:"channel"`
	Fields  map[string]any `json:"fields,omitempty"`
}

// TraceOutput is a workflow's trace, one entry per JSON Lines line.
type TraceOutput struct {
	toolutil.HintableOutput
	WorkflowID int64              `json:"workflow_id"`
	Entries    []TraceEntryOutput `json:"entries"`
}

// WorkflowToolOutput is one tool the Duo Workflow Service offers a flow: its
// name, its description and every other key the service describes it with.
type WorkflowToolOutput struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Details     map[string]any `json:"details,omitempty"`
}

// WorkflowToolListOutput is what the Duo Workflow Service says a flow may
// use: its tools and the evaluation dataset it names.
type WorkflowToolListOutput struct {
	toolutil.HintableOutput
	Tools       []WorkflowToolOutput `json:"tools"`
	EvalDataset any                  `json:"eval_dataset,omitempty"`
}

// AgentPrivilegeOutput is one privilege a flow's agent can be given.
type AgentPrivilegeOutput struct {
	ID             int64  `json:"id"`
	Name           string `json:"name"`
	Description    string `json:"description,omitempty"`
	DefaultEnabled bool   `json:"default_enabled"`
}

// AgentPrivilegeListOutput holds every privilege a flow's agent can be
// given.
type AgentPrivilegeListOutput struct {
	toolutil.HintableOutput
	AllPrivileges []AgentPrivilegeOutput `json:"all_privileges"`
}

// SessionFileOutput is a file attached to a workflow, with its contents
// base64-encoded when they were read.
type SessionFileOutput struct {
	toolutil.HintableOutput
	ID            int64  `json:"id"`
	WorkflowID    int64  `json:"workflow_id"`
	Filename      string `json:"filename,omitempty"`
	ContentType   string `json:"content_type,omitempty"`
	Size          int64  `json:"size"`
	ContentBase64 string `json:"content_base64,omitempty"`
}

// SessionFileDownloadOutput is the raw contents of a workflow's file.
type SessionFileDownloadOutput struct {
	toolutil.HintableOutput
	WorkflowID    int64  `json:"workflow_id"`
	FileID        int64  `json:"file_id"`
	ContentType   string `json:"content_type,omitempty"`
	ContentBase64 string `json:"content_base64"`
	SizeBytes     int    `json:"size_bytes"`
}

// workflowResponse decodes API::Entities::Ai::DuoWorkflows::Workflow.
type workflowResponse struct {
	ID                              int64    `json:"id"`
	WebURL                          string   `json:"web_url"`
	ProjectID                       *int64   `json:"project_id"`
	NamespaceID                     *int64   `json:"namespace_id"`
	ServiceAccountID                *int64   `json:"service_account_id"`
	AgentPrivileges                 []int64  `json:"agent_privileges"`
	AgentPrivilegesNames            []string `json:"agent_privileges_names"`
	PreApprovedAgentPrivileges      []int64  `json:"pre_approved_agent_privileges"`
	PreApprovedAgentPrivilegesNames []string `json:"pre_approved_agent_privileges_names"`
	WorkflowDefinition              string   `json:"workflow_definition"`
	Status                          string   `json:"status"`
	Summary                         *string  `json:"summary"`
	Title                           *string  `json:"title"`
	AllowAgentToRequestUser         bool     `json:"allow_agent_to_request_user"`
	Image                           *string  `json:"image"`
	Environment                     *string  `json:"environment"`
	AICatalogItemVersionID          *int64   `json:"ai_catalog_item_version_id"`
	Workload                        *struct {
		ID      any    `json:"id"`
		Message string `json:"message"`
	} `json:"workload"`
	MCPEnabled                    bool   `json:"mcp_enabled"`
	IncrementalCheckpointsEnabled bool   `json:"incremental_checkpoints_enabled"`
	GitLabURL                     string `json:"gitlab_url"`
}

// workflowCreateBody is the documented POST body, sent as JSON so the
// context keeps GitLab's capitalized keys. The two privilege lists are left
// out only when the caller left them out: an empty one withholds what GitLab
// grants by default.
type workflowCreateBody struct {
	Goal                       string         `json:"goal,omitempty"`
	ProjectID                  string         `json:"project_id,omitempty"`
	NamespaceID                string         `json:"namespace_id,omitempty"`
	WorkflowDefinition         string         `json:"workflow_definition,omitempty"`
	AICatalogItemConsumerID    *int64         `json:"ai_catalog_item_consumer_id,omitempty"`
	AICatalogItemVersionID     *int64         `json:"ai_catalog_item_version_id,omitempty"`
	StartWorkflow              *bool          `json:"start_workflow,omitempty"`
	AgentPrivileges            []int64        `json:"agent_privileges,omitzero"`
	PreApprovedAgentPrivileges []int64        `json:"pre_approved_agent_privileges,omitzero"`
	AllowAgentToRequestUser    *bool          `json:"allow_agent_to_request_user,omitempty"`
	AdditionalContext          []ContextInput `json:"additional_context,omitempty"`
	IssueID                    *int64         `json:"issue_id,omitempty"`
	MergeRequestID             *int64         `json:"merge_request_id,omitempty"`
	SourceBranch               string         `json:"source_branch,omitempty"`
	Image                      string         `json:"image,omitempty"`
	Environment                string         `json:"environment,omitempty"`
	Source                     string         `json:"source,omitempty"`
	CallbackHookID             *int64         `json:"callback_hook_id,omitempty"`
	ClientReference            string         `json:"client_reference,omitempty"`
}

// resumeBody is the POST body of a resume.
type resumeBody struct {
	HumanApproval bool   `json:"human_approval"`
	HumanMessage  string `json:"human_message,omitempty"`
}

// traceQuery is the query of a trace read, each key sent only when set.
type traceQuery struct {
	Full   *bool  `url:"full,omitempty"   json:"full,omitempty"`
	Thread string `url:"thread,omitempty" json:"thread,omitempty"`
}

// toolListQuery is the query of a tool listing.
type toolListQuery struct {
	WorkflowDefinition string `url:"workflow_definition,omitempty" json:"workflow_definition,omitempty"`
}

// toolListResponse decodes the tools and the evaluation dataset the Duo
// Workflow Service answers, in the protobuf JSON spelling GitLab passes on.
type toolListResponse struct {
	Tools       []map[string]any `json:"tools"`
	EvalDataset any              `json:"evalDataset"`
}

// sessionFileResponse decodes a session file as GitLab slices it from the
// record: an upload answers no data, a read the contents base64-encoded.
type sessionFileResponse struct {
	ID          int64  `json:"id"`
	WorkflowID  int64  `json:"workflow_id"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	Data        string `json:"data"`
}

// CreateWorkflow creates a flow and, with start_workflow, starts it, through
// POST /ai/duo_workflows/workflows.
func CreateWorkflow(ctx context.Context, client *gitlabclient.Client, in WorkflowCreateInput) (WorkflowOutput, error) {
	if (in.IssueID != nil || in.MergeRequestID != nil) && in.ProjectID == "" {
		return WorkflowOutput{}, fmt.Errorf("%s: %s", opCreateWorkflow, errWorkflowNoteableProject)
	}
	if !subset(in.PreApprovedAgentPrivileges, in.AgentPrivileges) {
		return WorkflowOutput{}, fmt.Errorf("%s: %s", opCreateWorkflow, errWorkflowPreApproved)
	}
	body := workflowCreateBody{
		Goal: in.Goal, ProjectID: string(in.ProjectID), NamespaceID: string(in.NamespaceID),
		WorkflowDefinition: in.WorkflowDefinition, AICatalogItemConsumerID: in.AICatalogItemConsumerID,
		AICatalogItemVersionID: in.AICatalogItemVersionID, StartWorkflow: in.StartWorkflow,
		AgentPrivileges: in.AgentPrivileges, PreApprovedAgentPrivileges: in.PreApprovedAgentPrivileges,
		AllowAgentToRequestUser: in.AllowAgentToRequestUser, AdditionalContext: in.AdditionalContext,
		IssueID: in.IssueID, MergeRequestID: in.MergeRequestID, SourceBranch: in.SourceBranch,
		Image: in.Image, Environment: in.Environment, Source: in.Source,
		CallbackHookID: in.CallbackHookID, ClientReference: in.ClientReference,
	}
	var w workflowResponse
	if _, err := send(ctx, client, call{opCreateWorkflow, workflowError}, http.MethodPost, workflowsPath, body, &w); err != nil {
		return WorkflowOutput{}, err
	}
	return toWorkflowOutput(&w), nil
}

// RestartWorkflow starts a failed or stopped workflow again as a new session,
// through POST /ai/duo_workflows/workflows/:workflow_id/restart. The answer
// is the new session.
func RestartWorkflow(ctx context.Context, client *gitlabclient.Client, in WorkflowRestartInput) (WorkflowOutput, error) {
	if in.WorkflowID <= 0 {
		return WorkflowOutput{}, toolutil.ErrRequiredInt64(opRestartWorkflow, paramWorkflowID)
	}
	var w workflowResponse
	if _, err := send(ctx, client, call{opRestartWorkflow, workflowError}, http.MethodPost, fmt.Sprintf(workflowRestartFormat, in.WorkflowID), nil, &w); err != nil {
		return WorkflowOutput{}, err
	}
	return toWorkflowOutput(&w), nil
}

// ResumeWorkflow hands a paused workflow the human decision it waits for,
// through POST /ai/duo_workflows/workflows/:workflow_id/resume.
func ResumeWorkflow(ctx context.Context, client *gitlabclient.Client, in WorkflowResumeInput) (WorkflowOutput, error) {
	if in.WorkflowID <= 0 {
		return WorkflowOutput{}, toolutil.ErrRequiredInt64(opResumeWorkflow, paramWorkflowID)
	}
	if in.HumanApproval == nil {
		return WorkflowOutput{}, fmt.Errorf("%s: %s", opResumeWorkflow, errResumeNeedsApproval)
	}
	body := resumeBody{HumanApproval: *in.HumanApproval, HumanMessage: in.HumanMessage}
	var w workflowResponse
	if _, err := send(ctx, client, call{opResumeWorkflow, workflowError}, http.MethodPost, fmt.Sprintf(workflowResumeFormat, in.WorkflowID), body, &w); err != nil {
		return WorkflowOutput{}, err
	}
	return toWorkflowOutput(&w), nil
}

// GetWorkflowTrace reads a workflow's trace, through
// GET /ai/duo_workflows/workflows/:workflow_id/trace.jsonl, and splits its
// JSON Lines into entries.
func GetWorkflowTrace(ctx context.Context, client *gitlabclient.Client, in WorkflowTraceInput) (TraceOutput, error) {
	if in.WorkflowID <= 0 {
		return TraceOutput{}, toolutil.ErrRequiredInt64(opTraceWorkflow, paramWorkflowID)
	}
	query := &traceQuery{Full: in.Full, Thread: in.Thread}
	data, _, err := sendRaw(ctx, client, call{opTraceWorkflow, traceError}, http.MethodGet, fmt.Sprintf(workflowTraceFormat, in.WorkflowID), query)
	if err != nil {
		return TraceOutput{}, err
	}
	entries, err := parseTrace(data)
	if err != nil {
		return TraceOutput{}, fmt.Errorf("%s: %w", opTraceWorkflow, err)
	}
	return TraceOutput{WorkflowID: in.WorkflowID, Entries: entries}, nil
}

// ListWorkflowTools lists the tools a flow may use, through
// GET /ai/duo_workflows/list_tools, which GitLab asks the Duo Workflow
// Service for.
func ListWorkflowTools(ctx context.Context, client *gitlabclient.Client, in WorkflowToolListInput) (WorkflowToolListOutput, error) {
	var resp toolListResponse
	if _, err := send(ctx, client, call{opListWorkflowTools, workflowError}, http.MethodGet, workflowToolsPath, &toolListQuery{WorkflowDefinition: in.WorkflowDefinition}, &resp); err != nil {
		return WorkflowToolListOutput{}, err
	}
	out := WorkflowToolListOutput{Tools: make([]WorkflowToolOutput, 0, len(resp.Tools)), EvalDataset: resp.EvalDataset}
	for _, tool := range resp.Tools {
		out.Tools = append(out.Tools, toWorkflowTool(tool))
	}
	return out, nil
}

// toWorkflowTool takes a tool's name and description out of the keys the
// service sent and keeps the rest as its details.
func toWorkflowTool(tool map[string]any) WorkflowToolOutput {
	out := WorkflowToolOutput{}
	out.Name, _ = tool["name"].(string)
	out.Description, _ = tool["description"].(string)
	delete(tool, "name")
	delete(tool, "description")
	if len(tool) > 0 {
		out.Details = tool
	}
	return out
}

// ListAgentPrivileges lists every privilege a flow's agent can be given,
// through GET /ai/duo_workflows/workflows/agent_privileges.
func ListAgentPrivileges(ctx context.Context, client *gitlabclient.Client, _ AgentPrivilegeListInput) (AgentPrivilegeListOutput, error) {
	var resp struct {
		AllPrivileges []AgentPrivilegeOutput `json:"all_privileges"`
	}
	if _, err := send(ctx, client, call{opListAgentPrivileges, workflowError}, http.MethodGet, agentPrivilegesPath, nil, &resp); err != nil {
		return AgentPrivilegeListOutput{}, err
	}
	out := AgentPrivilegeListOutput{AllPrivileges: resp.AllPrivileges}
	if out.AllPrivileges == nil {
		out.AllPrivileges = []AgentPrivilegeOutput{}
	}
	return out, nil
}

// UploadSessionFile attaches an image to a workflow, through
// POST /ai/duo_workflows/workflows/:workflow_id/session_files as a multipart
// form whose file field is the image.
func UploadSessionFile(ctx context.Context, client *gitlabclient.Client, in SessionFileUploadInput) (SessionFileOutput, error) {
	if err := ctx.Err(); err != nil {
		return SessionFileOutput{}, err
	}
	if in.WorkflowID <= 0 {
		return SessionFileOutput{}, toolutil.ErrRequiredInt64(opUploadSessionFile, paramWorkflowID)
	}
	if in.Filename == "" {
		return SessionFileOutput{}, toolutil.ErrRequiredString(opUploadSessionFile, "filename")
	}
	reader, err := toolutil.ReadFileOrBase64(opUploadSessionFile, in.FilePathLocal, in.ContentBase64)
	if err != nil {
		return SessionFileOutput{}, err
	}
	return uploadSessionFile(ctx, client, fmt.Sprintf(sessionFilesFormat, in.WorkflowID), reader, in.Filename)
}

// uploadSessionFile sends the multipart upload of reader to path. It takes
// the path rather than the workflow so the one way UploadRequest refuses a
// request, a path it cannot read, can be driven by a test: the handler
// formats an integer into it, so no real input reaches that branch.
func uploadSessionFile(ctx context.Context, client *gitlabclient.Client, path string, reader io.Reader, filename string) (SessionFileOutput, error) {
	req, err := client.GL().UploadRequest(http.MethodPost, path, reader, filename, gl.UploadFile, nil, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return SessionFileOutput{}, toolutil.WrapErrWithMessage(opUploadSessionFile, err)
	}
	var file sessionFileResponse
	if _, err = client.GL().Do(req, &file); err != nil {
		return SessionFileOutput{}, sessionFileError(opUploadSessionFile, err)
	}
	return toSessionFileOutput(&file), nil
}

// GetSessionFile reads a file attached to a workflow with its contents
// base64-encoded, through
// GET /ai/duo_workflows/workflows/:workflow_id/session_files/:file_id.
func GetSessionFile(ctx context.Context, client *gitlabclient.Client, in SessionFileGetInput) (SessionFileOutput, error) {
	if err := checkSessionFile(opGetSessionFile, in); err != nil {
		return SessionFileOutput{}, err
	}
	var file sessionFileResponse
	path := fmt.Sprintf(sessionFileFormat, in.WorkflowID, in.FileID)
	if _, err := send(gitlabclient.WithResponseLimit(ctx, toolutil.MaxDownloadBytes), client, call{opGetSessionFile, sessionFileError}, http.MethodGet, path, nil, &file); err != nil {
		return SessionFileOutput{}, err
	}
	return toSessionFileOutput(&file), nil
}

// DownloadSessionFile downloads the raw contents of a file attached to a
// workflow, through
// GET /ai/duo_workflows/workflows/:workflow_id/session_files/:file_id/raw.
func DownloadSessionFile(ctx context.Context, client *gitlabclient.Client, in SessionFileDownloadInput) (SessionFileDownloadOutput, error) {
	if err := checkSessionFile(opDownloadSessionFile, in); err != nil {
		return SessionFileDownloadOutput{}, err
	}
	data, contentType, err := sendRaw(ctx, client, call{opDownloadSessionFile, sessionFileError}, http.MethodGet, fmt.Sprintf(sessionFileRawFormat, in.WorkflowID, in.FileID), nil)
	if err != nil {
		return SessionFileDownloadOutput{}, err
	}
	return SessionFileDownloadOutput{
		WorkflowID: in.WorkflowID, FileID: in.FileID, ContentType: contentType,
		ContentBase64: base64.StdEncoding.EncodeToString(data), SizeBytes: len(data),
	}, nil
}

// checkSessionFile refuses a call that does not name the workflow and the
// file.
func checkSessionFile(op string, in SessionFileGetInput) error {
	if in.WorkflowID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramWorkflowID)
	}
	if in.FileID <= 0 {
		return toolutil.ErrRequiredInt64(op, paramFileID)
	}
	return nil
}

// subset reports whether every element of part is in whole. A nil whole is a
// grant the caller left to GitLab, so whether part fits it is GitLab's to
// judge, while an empty one grants nothing.
func subset(part, whole []int64) bool {
	if whole == nil {
		return true
	}
	in := make(map[int64]bool, len(whole))
	for _, id := range whole {
		in[id] = true
	}
	for _, id := range part {
		if !in[id] {
			return false
		}
	}
	return true
}

// parseTrace splits a JSON Lines trace into entries, each line's channel
// apart from its other keys. A blank line is skipped; a line that is not a
// JSON object is an error, since the trace would be read wrong without it.
func parseTrace(data []byte) ([]TraceEntryOutput, error) {
	entries := []TraceEntryOutput{}
	for i, line := range bytes.Split(data, []byte("\n")) {
		raw := bytes.TrimSpace(line)
		if len(raw) == 0 {
			continue
		}
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
			return nil, fmt.Errorf(errTraceLineNotJSON, i+1)
		}
		channel, _ := fields["channel"].(string)
		delete(fields, "channel")
		entry := TraceEntryOutput{Channel: channel}
		if len(fields) > 0 {
			entry.Fields = fields
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// toWorkflowOutput converts a decoded flow, its lists never nil so the
// structured output carries [] and not null.
func toWorkflowOutput(w *workflowResponse) WorkflowOutput {
	out := WorkflowOutput{
		ID: w.ID, WebURL: w.WebURL, ProjectID: w.ProjectID, NamespaceID: w.NamespaceID,
		ServiceAccountID: w.ServiceAccountID,
		AgentPrivileges:  nonNil(w.AgentPrivileges), AgentPrivilegesNames: nonNil(w.AgentPrivilegesNames),
		PreApprovedAgentPrivileges:      nonNil(w.PreApprovedAgentPrivileges),
		PreApprovedAgentPrivilegesNames: nonNil(w.PreApprovedAgentPrivilegesNames),
		WorkflowDefinition:              w.WorkflowDefinition, Status: w.Status,
		Summary: deref(w.Summary), Title: deref(w.Title), AllowAgentToRequestUser: w.AllowAgentToRequestUser,
		Image: deref(w.Image), Environment: deref(w.Environment), AICatalogItemVersionID: w.AICatalogItemVersionID,
		MCPEnabled: w.MCPEnabled, IncrementalCheckpointsEnabled: w.IncrementalCheckpointsEnabled, GitLabURL: w.GitLabURL,
	}
	if w.Workload != nil {
		out.Workload = &WorkloadOutput{ID: scalarText(w.Workload.ID), Message: w.Workload.Message}
	}
	return out
}

// toSessionFileOutput converts a decoded session file.
func toSessionFileOutput(f *sessionFileResponse) SessionFileOutput {
	return SessionFileOutput{
		ID: f.ID, WorkflowID: f.WorkflowID, Filename: f.Filename, ContentType: f.ContentType,
		Size: f.Size, ContentBase64: f.Data,
	}
}

// nonNil returns s, or an empty slice for nil.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// deref returns what p points at, or the zero value for nil.
func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// workflowError names what the caller can do about a refusal of the Duo
// Agent Platform: a 404 the switches it depends on beside an unknown
// workflow, a permission refusal what it requires, a 400 or 422 the
// documented constraints, and a 409 the restart already running.
func workflowError(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintWorkflowNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintWorkflowRefused)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest), toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(op, err, hintWorkflowInvalid)
	case toolutil.IsHTTPStatus(err, http.StatusConflict):
		return toolutil.WrapErrWithHint(op, err, hintWorkflowConflict)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// traceError is workflowError for a trace, whose body can also be over
// what one response carries: GitLab's own 413 and the download ceiling both
// say to ask for one thread.
func traceError(op string, err error) error {
	if toolutil.IsDownloadTooLarge(err) || toolutil.IsHTTPStatus(err, http.StatusRequestEntityTooLarge) {
		return toolutil.WrapErrWithHint(op, err, hintTraceTooLarge)
	}
	return workflowError(op, err)
}

// sessionFileError is workflowError for a session file, whose 404 also
// covers a workflow without uploads and the raw download's flag.
func sessionFileError(op string, err error) error {
	if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
		return toolutil.WrapErrWithHint(op, err, hintSessionFileGone)
	}
	if toolutil.IsDownloadTooLarge(err) {
		return toolutil.WrapErrWithHint(op, err, "the file exceeds what one MCP response carries; download it from GitLab directly")
	}
	return workflowError(op, err)
}
