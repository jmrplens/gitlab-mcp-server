// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns the canonical specs of the GitLab Duo actions.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		duoCreateSpec("workflow_create", toolutil.RouteAction(client, CreateWorkflow), toolWorkflowCreate),
		duoCreateSpec("workflow_restart", toolutil.RouteAction(client, RestartWorkflow), toolWorkflowRestart),
		duoCreateSpec("workflow_resume", toolutil.RouteAction(client, ResumeWorkflow), toolWorkflowResume),
		duoReadSpec("workflow_trace", toolutil.RouteAction(client, GetWorkflowTrace), toolWorkflowTrace),
		duoReadSpec("workflow_tool_list", toolutil.RouteAction(client, ListWorkflowTools), toolWorkflowToolList),
		duoReadSpec("workflow_agent_privilege_list", toolutil.RouteAction(client, ListAgentPrivileges), toolAgentPrivilegeList),
		duoCreateSpec("workflow_session_file_upload", toolutil.RouteAction(client, UploadSessionFile), toolSessionFileUpload),
		duoReadSpec("workflow_session_file_get", toolutil.RouteAction(client, GetSessionFile), toolSessionFileGet),
		duoReadSpec("workflow_session_file_download", toolutil.RouteAction(client, DownloadSessionFile), toolSessionFileDownload),
		duoCreateSpec("chat_completion", toolutil.RouteAction(client, AskChat), toolChatCompletion),
		duoReadSpec("git_command", toolutil.RouteAction(client, GenerateGitCommand), toolGitCommand),
		duoReadSpec("code_completion", toolutil.RouteAction(client, GenerateCodeCompletion), toolCodeCompletion),
		duoReadSpec("code_suggestions_enabled", toolutil.RouteAction(client, CheckCodeSuggestions), toolCodeSuggestionsEnabled),
		duoCreateSpec("agent_identity_register", toolutil.RouteAction(client, RegisterAgentIdentity), toolAgentIdentityRegister),
		duoCreateSpec("agent_session_create", toolutil.RouteAction(client, CreateAgentSession), toolAgentSessionCreate),
		duoReadSpec("agent_session_list", toolutil.RouteAction(client, ListAgentSessions), toolAgentSessionList),
		duoUpdateSpec("agent_session_complete", toolutil.RouteAction(client, CompleteAgentSession), toolAgentSessionComplete),
		duoCreateSpec("agent_audit_event_create", toolutil.RouteAction(client, IngestAgentAuditEvents), toolAgentAuditEventCreate),
	}
}

// The individual tools of the GitLab Duo actions, domain-first.
const (
	toolWorkflowCreate         = "gitlab_duo_workflow_create"
	toolWorkflowRestart        = "gitlab_duo_workflow_restart"
	toolWorkflowResume         = "gitlab_duo_workflow_resume"
	toolWorkflowTrace          = "gitlab_duo_workflow_trace"
	toolWorkflowToolList       = "gitlab_duo_workflow_tool_list"
	toolAgentPrivilegeList     = "gitlab_duo_workflow_agent_privilege_list"
	toolSessionFileUpload      = "gitlab_duo_workflow_session_file_upload"
	toolSessionFileGet         = "gitlab_duo_workflow_session_file_get"
	toolSessionFileDownload    = "gitlab_duo_workflow_session_file_download"
	toolChatCompletion         = "gitlab_duo_chat_completion"
	toolGitCommand             = "gitlab_duo_git_command"
	toolCodeCompletion         = "gitlab_duo_code_completion"
	toolCodeSuggestionsEnabled = "gitlab_duo_code_suggestions_enabled"
	toolAgentIdentityRegister  = "gitlab_duo_agent_identity_register"
	toolAgentSessionCreate     = "gitlab_duo_agent_session_create"
	toolAgentSessionList       = "gitlab_duo_agent_session_list"
	toolAgentSessionComplete   = "gitlab_duo_agent_session_complete"
	toolAgentAuditEventCreate  = "gitlab_duo_agent_audit_event_create"
)

// The canonical IDs of the GitLab Duo actions, as hints and related lists
// name them.
const (
	actionWorkflowCreate         = "duo.workflow_create"
	actionWorkflowRestart        = "duo.workflow_restart"
	actionWorkflowResume         = "duo.workflow_resume"
	actionWorkflowTrace          = "duo.workflow_trace"
	actionWorkflowToolList       = "duo.workflow_tool_list"
	actionAgentPrivilegeList     = "duo.workflow_agent_privilege_list"
	actionSessionFileUpload      = "duo.workflow_session_file_upload"
	actionSessionFileGet         = "duo.workflow_session_file_get"
	actionSessionFileDownload    = "duo.workflow_session_file_download"
	actionChatCompletion         = "duo.chat_completion"
	actionGitCommand             = "duo.git_command"
	actionCodeCompletion         = "duo.code_completion"
	actionCodeSuggestionsEnabled = "duo.code_suggestions_enabled"
	actionAgentIdentityRegister  = "duo.agent_identity_register"
	actionAgentSessionCreate     = "duo.agent_session_create"
	actionAgentSessionList       = "duo.agent_session_list"
	actionAgentSessionComplete   = "duo.agent_session_complete"
	actionAgentAuditEventCreate  = "duo.agent_audit_event_create"
)

// The values GitLab's params accept: the environments a flow runs in, what
// can say it started one (Workflow::CLIENT_SOURCE_TYPES), the resources a
// Chat question can be about, a completion's intents and what triggers a
// generation (Instruction::GENERATION_TRIGGER_TYPES), the agent
// types and sync types of an external session (AGENT_TYPES and
// Ai::Governance::Session.sync_types), the statuses a session listing
// filters by and the two a session ends in.
var (
	workflowEnvironments = []string{"ide", "web", "chat_partial", "chat", "ambient"}
	workflowSources      = []string{
		"merge_request_code_conflict", "merge_request_dependency_bump", "merge_request_fix_pipeline",
		"merge_request_resolve_discussion", "work_item_to_merge_request", "work_item_plan_to_merge_request",
		"work_item_update_implementation", "fix_pipeline", "convert_platform_ci_pipeline",
		"vulnerability_leaked_token_rotation", "duo_cli_interactive", "duo_cli_run", "duo_cli_acp",
		"ide_extension", "web_chat", "mobile_chat",
	}
	generationTypes   = []string{"comment", "empty_function", "small_file"}
	chatResourceTypes = []string{"issue", "epic", "group", "project", "merge_request", "commit", "build", "work_item"}
	// Ai::AdditionalContext::DUO_CHAT_CONTEXT_CATEGORIES at 19.7.0-ee.
	chatContextCategories = []string{
		"file", "snippet", "merge_request", "issue", "dependency", "local_git", "terminal", "user_rule", "repository",
		"directory", "agent_user_environment", "attachments",
	}
	completionIntents     = []string{"completion", "generation"}
	completionContextType = []string{"file", "snippet"}
	agentTypes            = []string{"claude-code", "opencode", "cursor", "codex"}
	agentSyncTypes        = []string{"hook", "fallback", "manual"}
	agentSessionStatuses  = []string{"created", "running", "finished", "failed", "stopped"}
	agentSessionEndStates = []string{"completed", "failed"}
)

// duoReadSpec builds a read of GitLab Duo.
func duoReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewReadActionSpec(name, route, duoOptions(individualTool))
}

// duoCreateSpec builds an action that starts or records something: a flow,
// a session, an identity, an upload, a Chat question GitLab keeps in the
// history.
func duoCreateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewCreateActionSpec(name, route, duoOptions(individualTool))
}

// duoUpdateSpec builds the change of an external agent session.
func duoUpdateSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	return toolutil.NewUpdateActionSpec(name, route, duoOptions(individualTool))
}

// duoOptions fills the metadata of one GitLab Duo action from duoMeta. Every
// action is Premium (doc/api/duo_agent_platform_flows.md, and route_setting
// :tier, :premium on the external agent routes), which the catalog group's
// tier states as well.
func duoOptions(individualTool string) toolutil.ActionSpecOptions {
	meta := duoMeta[individualTool]
	return toolutil.ActionSpecOptions{
		Aliases:              append([]string{individualTool}, meta.aliases...),
		Tags:                 append([]string{"duo", "ai"}, meta.tags...),
		Usage:                meta.usage,
		RelatedActions:       meta.related,
		ParameterGuidance:    meta.guidance,
		InputSchemaOverrides: meta.enums,
		OpenWorld:            true,
		Edition:              "premium",
		OwnerPackage:         "duo",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: meta.description,
		},
	}
}

// duoActionMeta is the discovery metadata of one GitLab Duo action.
type duoActionMeta struct {
	usage       string
	aliases     []string
	tags        []string
	related     []string
	description string
	guidance    map[string]toolutil.ParameterGuidance
	enums       []toolutil.InputSchemaOverride
}

// duoAvailability is what every Duo usage says about the switches it
// depends on.
const duoAvailability = " Needs GitLab Premium or Ultimate with GitLab Duo on for the namespace and a Duo seat or Duo Core access for the caller."

// The guidance of the parameters that name a workflow, a file, a session or
// an identity.
var (
	workflowGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "duo_workflow_id",
		ValueSource:      "The id duo.workflow_create or duo.workflow_restart answered, or the number at the end of a session's web_url.",
		ExampleBinding:   "params.workflow_id:42",
		CommonConfusions: []string{"A restart answers a new session with its own id, and the original workflow keeps its id and status."},
	}
	fileGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "duo_session_file_id",
		ValueSource:    "The id duo.workflow_session_file_upload answered for the image.",
		ExampleBinding: "params.file_id:1",
	}
	sessionGuidance = toolutil.ParameterGuidance{
		SemanticRole:     "external_agent_session_id",
		ValueSource:      "The id duo.agent_session_create answered, or one from duo.agent_session_list.",
		ExampleBinding:   "params.session_id:7",
		CommonConfusions: []string{"An external agent session is not a Duo Agent Platform workflow: pass a session id here, not a workflow_id."},
	}
	identityGuidance = toolutil.ParameterGuidance{
		SemanticRole:   "external_agent_identity_id",
		ValueSource:    "The id duo.agent_identity_register answered for this agent and machine.",
		ExampleBinding: "params.agent_identity_id:3",
	}
)

// workflowIDGuidance names one workflow.
var workflowIDGuidance = map[string]toolutil.ParameterGuidance{"workflow_id": workflowGuidance}

// duoMeta holds the discovery metadata of every GitLab Duo action, keyed by
// its individual tool.
var duoMeta = map[string]duoActionMeta{
	toolWorkflowCreate: {
		usage:       "Create a GitLab Duo Agent Platform flow for a project or a namespace with a goal and a workflow_definition (or an AI Catalog item consumer), and start it with start_workflow:true. Choose the agent's privileges from duo.workflow_agent_privilege_list. Returns the session with its id, web_url and status." + duoAvailability,
		aliases:     []string{"start a duo flow", "trigger agent platform flow", "create duo workflow", "run duo agent"},
		tags:        []string{"workflow", "agent_platform"},
		related:     []string{actionAgentPrivilegeList, actionWorkflowTrace, actionWorkflowResume, actionWorkflowToolList},
		description: "Create, and optionally start, a GitLab Duo Agent Platform flow. Returns: the session with id, web_url, status, privileges and workload. See also: gitlab_duo_workflow_trace, gitlab_duo_workflow_agent_privilege_list.",
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("environment", workflowEnvironments...),
			toolutil.SchemaEnumOverride("source", workflowSources...),
		},
	},
	toolWorkflowRestart: {
		usage:       "Restart a project workflow that failed or was stopped as a new session with the same flow, goal and privileges. The original keeps its status, and the answer is the new session, with its own id." + duoAvailability,
		aliases:     []string{"restart duo flow", "retry agent platform session", "rerun failed duo workflow"},
		tags:        []string{"workflow", "agent_platform"},
		related:     []string{actionWorkflowTrace, actionWorkflowCreate},
		description: "Restart a failed or stopped GitLab Duo Agent Platform workflow as a new session. Returns: the new session with id, web_url and status. See also: gitlab_duo_workflow_trace, gitlab_duo_workflow_create.",
		guidance:    workflowIDGuidance,
	},
	toolWorkflowResume: {
		usage:       "Resume a paused workflow with the human decision it waits for: human_approval true approves, false declines, with an optional human_message the agent reads." + duoAvailability,
		aliases:     []string{"resume duo flow", "approve duo agent", "answer paused agent platform session"},
		tags:        []string{"workflow", "agent_platform"},
		related:     []string{actionWorkflowTrace, actionWorkflowCreate},
		description: "Resume a paused GitLab Duo Agent Platform workflow with a human decision. Returns: the workflow with its status and workload. See also: gitlab_duo_workflow_trace.",
		guidance:    workflowIDGuidance,
	},
	toolWorkflowTrace: {
		usage:       "Read a workflow's trace: its goal and the entries of its ui_chat_log, plan and status channels, one per JSON Lines line. thread:\"latest\" narrows it to the most recent thread, and full:true adds the internal channels, for the workflow's owner only." + duoAvailability,
		aliases:     []string{"duo flow trace", "agent platform session log", "what did the duo agent do"},
		tags:        []string{"workflow", "agent_platform", "trace"},
		related:     []string{actionWorkflowResume, actionWorkflowRestart, actionSessionFileGet},
		description: "Read the trace of a GitLab Duo Agent Platform workflow. Returns: each line's channel and fields, the goal first. See also: gitlab_duo_workflow_resume, gitlab_duo_workflow_restart.",
		guidance:    workflowIDGuidance,
	},
	toolWorkflowToolList: {
		usage:       "List the tools the Duo Agent Platform offers a flow, as the Duo Workflow Service describes them, optionally for one workflow_definition." + duoAvailability,
		aliases:     []string{"duo agent platform tools", "what tools can a duo flow use", "list duo workflow tools"},
		tags:        []string{"workflow", "agent_platform"},
		related:     []string{actionWorkflowCreate, actionAgentPrivilegeList},
		description: "List the tools the GitLab Duo Agent Platform offers a flow. Returns: each tool as the Duo Workflow Service describes it. See also: gitlab_duo_workflow_create, gitlab_duo_workflow_agent_privilege_list.",
	},
	toolAgentPrivilegeList: {
		usage:       "List every privilege a Duo Agent Platform flow's agent can be given, with its id, name, description and whether it is on by default. Pass the ids as agent_privileges and pre_approved_agent_privileges of duo.workflow_create." + duoAvailability,
		aliases:     []string{"duo agent privileges", "what can a duo agent do", "agent platform permissions"},
		tags:        []string{"workflow", "agent_platform"},
		related:     []string{actionWorkflowCreate, actionWorkflowToolList},
		description: "List the privileges a GitLab Duo Agent Platform agent can be given. Returns: each privilege's id, name, description and default. See also: gitlab_duo_workflow_create.",
	},
	toolSessionFileUpload: {
		usage:       "Attach an image to a Duo Agent Platform workflow, from a local file_path or content_base64, under filename. Needs a workflow with session file uploads on." + duoAvailability,
		aliases:     []string{"attach image to duo session", "upload duo session file", "add screenshot to duo flow"},
		tags:        []string{"workflow", "agent_platform", "upload"},
		related:     []string{actionSessionFileGet, actionSessionFileDownload, actionWorkflowTrace},
		description: "Upload an image to a GitLab Duo Agent Platform workflow. Returns: the file's id, filename, content type and size. See also: gitlab_duo_workflow_session_file_get.",
		guidance:    workflowIDGuidance,
		// The image comes from exactly one of the two sources, which the
		// handler holds a call to before it sends anything.
		enums: []toolutil.InputSchemaOverride{toolutil.SchemaOneOfRequired("file_path", "content_base64")},
	},
	toolSessionFileGet: {
		usage:       "Read a file attached to a Duo Agent Platform workflow, with its contents base64-encoded." + duoAvailability,
		aliases:     []string{"get duo session file", "read duo flow attachment", "show image attached to duo session"},
		tags:        []string{"workflow", "agent_platform"},
		related:     []string{actionSessionFileDownload, actionSessionFileUpload},
		description: "Get a file attached to a GitLab Duo Agent Platform workflow. Returns: the file's id, filename, content type, size and base64 contents. See also: gitlab_duo_workflow_session_file_download.",
		guidance:    map[string]toolutil.ParameterGuidance{"workflow_id": workflowGuidance, "file_id": fileGuidance},
	},
	toolSessionFileDownload: {
		usage:       "Download the raw contents of a file attached to a Duo Agent Platform workflow, base64-encoded with the media type GitLab declared. GitLab serves it behind the duo_workflow_session_file_persistent_uploads feature flag, and duo.workflow_session_file_get reads the same file without it." + duoAvailability,
		aliases:     []string{"download duo session file", "raw duo flow attachment"},
		tags:        []string{"workflow", "agent_platform", "download"},
		related:     []string{actionSessionFileGet, actionSessionFileUpload},
		description: "Download the raw contents of a file attached to a GitLab Duo Agent Platform workflow. Returns: the base64 contents, media type and size. See also: gitlab_duo_workflow_session_file_get.",
		guidance:    map[string]toolutil.ParameterGuidance{"workflow_id": workflowGuidance, "file_id": fileGuidance},
	},
	toolChatCompletion: {
		usage:       "Ask GitLab Duo Chat a question in content, optionally about a resource (resource_type and resource_id, a commit with project_id), a current_file or additional_context. GitLab keeps the question in the Chat history, which with_clean_history:true resets. Behind the access_rest_chat feature flag, and on GitLab.com the API is for GitLab team members only." + duoAvailability,
		aliases:     []string{"ask duo chat", "duo chat question", "gitlab ai chat"},
		tags:        []string{"chat"},
		related:     []string{actionGitCommand, actionCodeCompletion},
		description: "Ask GitLab Duo Chat a question. Returns: Duo Chat's answer. See also: gitlab_duo_git_command, gitlab_duo_code_completion.",
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("resource_type", chatResourceTypes...),
			toolutil.SchemaEnumOverride("additional_context.category", chatContextCategories...),
		},
	},
	toolGitCommand: {
		usage:       "Ask GitLab Duo for the Git commands a description in natural language stands for, such as squash my last three commits. The prompt must be shorter than 300 characters." + duoAvailability,
		aliases:     []string{"generate git command", "natural language to git", "which git command"},
		tags:        []string{"git"},
		related:     []string{actionChatCompletion},
		description: "Generate Git commands from a description in natural language. Returns: the candidate answers GitLab Duo gave. See also: gitlab_duo_chat_completion.",
	},
	toolCodeCompletion: {
		usage:       "Ask GitLab Duo Code Suggestions to complete or generate code in current_file at the cursor (content_above_cursor and content_below_cursor), with intent completion or generation and optional context files or snippets. stream:true returns the streamed text as received." + duoAvailability,
		aliases:     []string{"code suggestion", "complete code with duo", "generate code completion"},
		tags:        []string{"code_suggestions"},
		related:     []string{actionCodeSuggestionsEnabled, actionChatCompletion},
		description: "Generate code completions with GitLab Duo Code Suggestions. Returns: the completions with the model that wrote them. See also: gitlab_duo_code_suggestions_enabled.",
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("intent", completionIntents...),
			toolutil.SchemaEnumOverride("context.type", completionContextType...),
			toolutil.SchemaEnumOverride("generation_type", generationTypes...),
		},
	},
	toolCodeSuggestionsEnabled: {
		usage:       "Check whether Code Suggestions is on for a project, by its full project_path: GitLab answers enabled when the project or its group has it on and refuses otherwise, which this action reports as enabled false with the reason." + duoAvailability,
		aliases:     []string{"is code suggestions enabled", "check duo code suggestions", "code suggestions status"},
		tags:        []string{"code_suggestions"},
		related:     []string{actionCodeCompletion},
		description: "Check whether GitLab Duo Code Suggestions is on for a project. Returns: whether it is enabled and why not. See also: gitlab_duo_code_completion.",
	},
	toolAgentIdentityRegister: {
		usage:       "Register an external coding agent's identity on a project for the caller, by agent_type and the SHA-256 machine_fingerprint, or get back the one already registered for the same agent and machine. GitLab serves it behind the ai_agent_session_tracking feature flag." + duoAvailability,
		aliases:     []string{"register external agent", "register coding agent identity", "ai agent identity"},
		tags:        []string{"external_agent"},
		related:     []string{actionAgentSessionCreate, actionAgentSessionList},
		description: "Register an external agent identity on a project. Returns: the identity's id, agent type, creation and revocation times. See also: gitlab_duo_agent_session_create.",
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("agent_type", agentTypes...),
			toolutil.SchemaPatternOverride("machine_fingerprint", sha256Pattern),
		},
	},
	toolAgentSessionCreate: {
		usage:       "Create an external coding agent session on a project for a registered identity, with the agent_type, the sync_type and optionally a goal, a start time and an idempotency_key that makes a retry return the session already created." + duoAvailability,
		aliases:     []string{"start external agent session", "record coding agent session", "create ai agent session"},
		tags:        []string{"external_agent"},
		related:     []string{actionAgentIdentityRegister, actionAgentSessionComplete, actionAgentAuditEventCreate, actionAgentSessionList},
		description: "Create an external agent session on a project. Returns: the session with id, status, agent and versions. See also: gitlab_duo_agent_session_complete, gitlab_duo_agent_audit_event_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"agent_identity_id": identityGuidance},
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("agent_type", agentTypes...),
			toolutil.SchemaEnumOverride("sync_type", agentSyncTypes...),
		},
	},
	toolAgentSessionList: {
		usage:       "List the caller's external coding agent sessions on a project, newest first, filtered by agent_type, status and creation time, with pagination." + duoAvailability,
		aliases:     []string{"list external agent sessions", "coding agent sessions of a project", "ai agent session history"},
		tags:        []string{"external_agent"},
		related:     []string{actionAgentSessionCreate, actionAgentSessionComplete},
		description: "List the external agent sessions of a project. Returns: each session's id, agent, status and times, with pagination. See also: gitlab_duo_agent_session_create.",
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("agent_type", agentTypes...),
			toolutil.SchemaEnumOverride("status", agentSessionStatuses...),
		},
	},
	toolAgentSessionComplete: {
		usage:       "Mark an external coding agent session the caller created as completed or failed, optionally with the SHA-256 of its transcript." + duoAvailability,
		aliases:     []string{"complete external agent session", "finish coding agent session", "fail ai agent session"},
		tags:        []string{"external_agent"},
		related:     []string{actionAgentSessionList, actionAgentAuditEventCreate},
		description: "Complete or fail an external agent session. Returns: the session with its final status and times. See also: gitlab_duo_agent_session_list.",
		guidance:    map[string]toolutil.ParameterGuidance{"session_id": sessionGuidance},
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaEnumOverride("status", agentSessionEndStates...),
			toolutil.SchemaPatternOverride("jsonl_sha256", sha256Pattern),
		},
	},
	toolAgentAuditEventCreate: {
		usage:       "Post up to 500 audit events of an external coding agent session the caller created, each with an event_name, a UUID cloud_event_id GitLab deduplicates by, an occurred_at within the last 90 days and optional details. GitLab queues them for storage and answers how many it accepted." + duoAvailability,
		aliases:     []string{"external agent audit events", "record coding agent audit trail", "ingest ai agent events"},
		tags:        []string{"external_agent", "audit"},
		related:     []string{actionAgentSessionCreate, actionAgentSessionComplete},
		description: "Ingest the audit events of an external agent session. Returns: how many events GitLab accepted. See also: gitlab_duo_agent_session_create.",
		guidance:    map[string]toolutil.ParameterGuidance{"session_id": sessionGuidance},
		enums: []toolutil.InputSchemaOverride{
			toolutil.SchemaPatternOverride("events.cloud_event_id", uuidPattern),
			toolutil.SchemaFormatOverride("events.occurred_at", "date-time"),
		},
	},
}
