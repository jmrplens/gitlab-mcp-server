// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package duo

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes the workflow actions send, for workflow 42 and file 3.
const (
	workflowsRoute       = "/api/v4/ai/duo_workflows/workflows"
	restartRoute         = "/api/v4/ai/duo_workflows/workflows/42/restart"
	resumeRoute          = "/api/v4/ai/duo_workflows/workflows/42/resume"
	traceRoute           = "/api/v4/ai/duo_workflows/workflows/42/trace.jsonl"
	toolsRoute           = "/api/v4/ai/duo_workflows/list_tools"
	agentPrivilegesRoute = "/api/v4/ai/duo_workflows/workflows/agent_privileges"
	sessionFilesRoute    = "/api/v4/ai/duo_workflows/workflows/42/session_files"
	sessionFileRoute     = "/api/v4/ai/duo_workflows/workflows/42/session_files/3"
	sessionFileRawRoute  = "/api/v4/ai/duo_workflows/workflows/42/session_files/3/raw"
)

// workflowAnswer is a flow as API::Entities::Ai::DuoWorkflows::Workflow
// renders a project's, with a numeric workload ID and the nullable fields
// sent as null.
const workflowAnswer = `{
	"id":42,"web_url":"https://gitlab.example.com/g/p/-/automate/agent-sessions/42","project_id":7,"namespace_id":null,
	"service_account_id":31,"agent_privileges":[1,2],"agent_privileges_names":["read_write_files","read_only_gitlab"],
	"pre_approved_agent_privileges":[2],"pre_approved_agent_privileges_names":["read_only_gitlab"],
	"workflow_definition":"developer/v1","status":"created","summary":null,"title":"Fix | the pipeline",
	"allow_agent_to_request_user":true,"image":null,"environment":"web","ai_catalog_item_version_id":null,
	"workload":{"id":99,"message":"Workload started"},"mcp_enabled":true,"incremental_checkpoints_enabled":true,
	"gitlab_url":"https://gitlab.example.com"
}`

// wantWorkflow is workflowAnswer decoded.
func wantWorkflow() WorkflowOutput {
	return WorkflowOutput{
		ID: 42, WebURL: "https://gitlab.example.com/g/p/-/automate/agent-sessions/42", ProjectID: new(int64(7)), ServiceAccountID: new(int64(31)),
		AgentPrivileges: []int64{1, 2}, AgentPrivilegesNames: []string{"read_write_files", "read_only_gitlab"},
		PreApprovedAgentPrivileges: []int64{2}, PreApprovedAgentPrivilegesNames: []string{"read_only_gitlab"},
		WorkflowDefinition: "developer/v1", Status: "created", Title: "Fix | the pipeline",
		AllowAgentToRequestUser: true, Environment: "web", Workload: &WorkloadOutput{ID: "99", Message: "Workload started"},
		MCPEnabled: true, IncrementalCheckpointsEnabled: true, GitLabURL: "https://gitlab.example.com",
	}
}

// TestCreateWorkflow_SendsOnlyWhatWasGivenAndDecodesTheFlow asserts that a
// create posts the attributes the caller set, the context with GitLab's
// capitalized keys, and decodes every field of the answer.
func TestCreateWorkflow_SendsOnlyWhatWasGivenAndDecodesTheFlow(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, workflowAnswer, "")
	start := true
	iid := int64(5)
	out, err := CreateWorkflow(t.Context(), client, WorkflowCreateInput{
		Goal: "Fix the pipeline", ProjectID: "g/p", WorkflowDefinition: "developer/v1", StartWorkflow: &start,
		AgentPrivileges: []int64{1, 2}, PreApprovedAgentPrivileges: []int64{2}, IssueID: &iid,
		AdditionalContext: []ContextInput{{Category: "file", Content: `{"path":"a.go"}`}},
	})
	if err != nil {
		t.Fatalf("CreateWorkflow() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, workflowsRoute)
	assertBodyKeys(t, got, "goal", "project_id", "workflow_definition", "start_workflow", "agent_privileges", "pre_approved_agent_privileges", "issue_id", "additional_context")
	if !strings.Contains(string(got.body["additional_context"]), `"Category":"file"`) {
		t.Errorf("additional_context = %s, want the capitalized Category key", got.body["additional_context"])
	}
	if !reflect.DeepEqual(out, wantWorkflow()) {
		t.Errorf("CreateWorkflow() = %+v, want %+v", out, wantWorkflow())
	}
}

// TestCreateWorkflow_EveryAttribute_IsSentUnderGitLabsName asserts that a
// create sets every attribute the input offers in the body under the name
// POST /ai/duo_workflows/workflows declares (ee/lib/api/ai/duo_workflows/
// workflows.rb), so none of them is dropped on the way from the input to the
// request.
func TestCreateWorkflow_EveryAttribute_IsSentUnderGitLabsName(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, workflowAnswer, "")
	start, ask := true, false
	consumer, version, iid, mr, hook := int64(11), int64(12), int64(5), int64(6), int64(13)
	if _, err := CreateWorkflow(t.Context(), client, WorkflowCreateInput{
		Goal: "Fix the pipeline", ProjectID: "g/p", NamespaceID: "g", WorkflowDefinition: "developer/v1",
		AICatalogItemConsumerID: &consumer, AICatalogItemVersionID: &version, StartWorkflow: &start,
		AgentPrivileges: []int64{1, 2}, PreApprovedAgentPrivileges: []int64{2}, AllowAgentToRequestUser: &ask,
		AdditionalContext: []ContextInput{{Category: "file", Content: `{"path":"a.go"}`}},
		IssueID:           &iid, MergeRequestID: &mr, SourceBranch: "fix", Image: "ruby:3.3", Environment: "ambient",
		Source: "ide_extension", CallbackHookID: &hook, ClientReference: "ticket-9",
	}); err != nil {
		t.Fatalf("CreateWorkflow() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, workflowsRoute)
	assertBodyKeys(t, got,
		"goal", "project_id", "namespace_id", "workflow_definition", "ai_catalog_item_consumer_id",
		"ai_catalog_item_version_id", "start_workflow", "agent_privileges", "pre_approved_agent_privileges",
		"allow_agent_to_request_user", "additional_context", "issue_id", "merge_request_id", "source_branch",
		"image", "environment", "source", "callback_hook_id", "client_reference")
	if string(got.body["allow_agent_to_request_user"]) != "false" {
		t.Errorf("allow_agent_to_request_user = %s, want the false the caller set", got.body["allow_agent_to_request_user"])
	}
	if string(got.body["namespace_id"]) != `"g"` || string(got.body["client_reference"]) != `"ticket-9"` {
		t.Errorf("body = %s, want namespace_id and client_reference as given", got.raw)
	}
}

// TestCreateWorkflow_RefusesWhatGitLabRefuses asserts the two refusals made
// before a request: a noteable without its project and pre-approved
// privileges outside the granted ones.
func TestCreateWorkflow_RefusesWhatGitLabRefuses(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, workflowAnswer, "")
	iid := int64(5)
	cases := map[string]struct {
		in   WorkflowCreateInput
		want string
	}{
		"issue without project":         {in: WorkflowCreateInput{IssueID: &iid}, want: "need project_id"},
		"merge request without project": {in: WorkflowCreateInput{MergeRequestID: &iid}, want: "need project_id"},
		"pre-approved outside granted": {
			in:   WorkflowCreateInput{AgentPrivileges: []int64{1}, PreApprovedAgentPrivileges: []int64{2}},
			want: "subset",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := CreateWorkflow(t.Context(), client, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("CreateWorkflow() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
	if got.method != "" {
		t.Errorf("a refused create reached GitLab: %s %s", got.method, got.path)
	}
}

// TestCreateWorkflow_Privileges_TellNoneFromLeftOut holds the two privilege
// lists to the three things a caller can say. GitLab reads a list left out as
// its defaults, which let the agent write, so an empty one the handler dropped
// started a flow with the privileges the caller meant to withhold.
func TestCreateWorkflow_Privileges_TellNoneFromLeftOut(t *testing.T) {
	testutil.AssertPresence(t, map[string]any{"goal": "Read the code"}, []testutil.PresenceCase{
		{Name: "left out", Want: map[string]string{"agent_privileges": "", "pre_approved_agent_privileges": ""}},
		{
			Name:   "none",
			Params: map[string]any{"agent_privileges": []any{}, "pre_approved_agent_privileges": []any{}},
			Want:   map[string]string{"agent_privileges": "[]", "pre_approved_agent_privileges": "[]"},
		},
		{
			Name:   "some, none of them pre-approved",
			Params: map[string]any{"agent_privileges": []any{1, 2}, "pre_approved_agent_privileges": []any{}},
			Want:   map[string]string{"agent_privileges": "[1,2]", "pre_approved_agent_privileges": "[]"},
		},
	}, func(t *testing.T, params map[string]any) testutil.Carried {
		t.Helper()
		input, err := toolutil.UnmarshalParams[WorkflowCreateInput](params)
		if err != nil {
			t.Fatalf("UnmarshalParams() error: %v", err)
		}
		client, recorder := testutil.RecordWrites(t, `{}`, workflowAnswer)
		if _, err = CreateWorkflow(t.Context(), client, input); err != nil {
			t.Fatalf("CreateWorkflow() error: %v", err)
		}
		return recorder.Member
	})
}

// TestRestartWorkflow_SendsTheRouteAndDecodesTheNewSession asserts that a
// restart posts no body to its route and decodes the session answered.
func TestRestartWorkflow_SendsTheRouteAndDecodesTheNewSession(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, workflowAnswer, "")
	out, err := RestartWorkflow(t.Context(), client, WorkflowRestartInput{WorkflowID: 42})
	if err != nil {
		t.Fatalf("RestartWorkflow() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, restartRoute)
	if out.ID != 42 || out.Workload == nil || out.Workload.ID != "99" {
		t.Errorf("RestartWorkflow() = %+v, want workflow 42 with workload 99", out)
	}
	if _, err = RestartWorkflow(t.Context(), client, WorkflowRestartInput{}); err == nil {
		t.Error("RestartWorkflow() without workflow_id error = nil, want it refused")
	}
}

// TestResumeWorkflow_SendsTheDecision asserts that a resume posts
// human_approval, false included, and the message only when set, and that a
// missing decision is refused before a request.
func TestResumeWorkflow_SendsTheDecision(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, workflowAnswer, "")
	declined := false
	if _, err := ResumeWorkflow(t.Context(), client, WorkflowResumeInput{WorkflowID: 42, HumanApproval: &declined}); err != nil {
		t.Fatalf("ResumeWorkflow() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, resumeRoute)
	assertBodyKeys(t, got, "human_approval")
	if string(got.body["human_approval"]) != "false" {
		t.Errorf("human_approval = %s, want false", got.body["human_approval"])
	}
	approved := true
	if _, err := ResumeWorkflow(t.Context(), client, WorkflowResumeInput{WorkflowID: 42, HumanApproval: &approved, HumanMessage: "go"}); err != nil {
		t.Fatalf("ResumeWorkflow() error: %v", err)
	}
	assertBodyKeys(t, got, "human_approval", "human_message")
	t.Run("refusals", func(t *testing.T) {
		if _, err := ResumeWorkflow(t.Context(), client, WorkflowResumeInput{WorkflowID: 42}); err == nil || !strings.Contains(err.Error(), "human_approval") {
			t.Errorf("ResumeWorkflow() without a decision error = %v, want it to name human_approval", err)
		}
		if _, err := ResumeWorkflow(t.Context(), client, WorkflowResumeInput{HumanApproval: &approved}); err == nil {
			t.Error("ResumeWorkflow() without workflow_id error = nil, want it refused")
		}
	})
}

// TestGetWorkflowTrace_SplitsTheLines asserts that the trace is read with
// the query the caller set, and that each JSON Lines line becomes an entry
// with its channel apart, a blank line skipped and a line that says nothing
// but its channel left with no fields at all.
func TestGetWorkflowTrace_SplitsTheLines(t *testing.T) {
	body := `{"channel":"goal","value":"Fix it"}` + "\n\n" + `{"channel":"ui_chat_log","message_type":"agent","content":"Done"}` + "\n" + `{"channel":"end"}` + "\n"
	client, got := recordingClient(t, http.StatusOK, body, "application/x-ndjson")
	full := true
	out, err := GetWorkflowTrace(t.Context(), client, WorkflowTraceInput{WorkflowID: 42, Full: &full, Thread: "latest"})
	if err != nil {
		t.Fatalf("GetWorkflowTrace() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, traceRoute)
	if got.query.Get("full") != "true" || got.query.Get("thread") != "latest" {
		t.Errorf("query = %v, want full=true and thread=latest", got.query)
	}
	want := []TraceEntryOutput{
		{Channel: "goal", Fields: map[string]any{"value": "Fix it"}},
		{Channel: "ui_chat_log", Fields: map[string]any{"message_type": "agent", "content": "Done"}},
		{Channel: "end"},
	}
	if out.WorkflowID != 42 || !reflect.DeepEqual(out.Entries, want) {
		t.Errorf("GetWorkflowTrace() = %+v, want %+v", out, want)
	}
}

// TestGetWorkflowTrace_Refusals asserts the trace's failures: no workflow,
// a line that is not JSON, GitLab's 413 and its 404, each with its hint.
func TestGetWorkflowTrace_Refusals(t *testing.T) {
	t.Run("no workflow", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusOK, "", "application/x-ndjson")
		if _, err := GetWorkflowTrace(t.Context(), client, WorkflowTraceInput{}); err == nil {
			t.Error("GetWorkflowTrace() error = nil, want workflow_id required")
		}
	})
	t.Run("line not JSON", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusOK, "not json\n", "application/x-ndjson")
		if _, err := GetWorkflowTrace(t.Context(), client, WorkflowTraceInput{WorkflowID: 42}); err == nil || !strings.Contains(err.Error(), "line 1") {
			t.Errorf("GetWorkflowTrace() error = %v, want line 1 named", err)
		}
	})
	t.Run("line with no object", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusOK, `{"channel":"goal"}`+"\nnull\n", "application/x-ndjson")
		if _, err := GetWorkflowTrace(t.Context(), client, WorkflowTraceInput{WorkflowID: 42}); err == nil || !strings.Contains(err.Error(), "line 2 is not a JSON object") {
			t.Errorf("GetWorkflowTrace() error = %v, want line 2 named", err)
		}
	})
	t.Run("too large", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusRequestEntityTooLarge, `{"message":"too large"}`, "")
		if _, err := GetWorkflowTrace(t.Context(), client, WorkflowTraceInput{WorkflowID: 42}); err == nil || !strings.Contains(err.Error(), "thread") {
			t.Errorf("GetWorkflowTrace() error = %v, want the thread hint", err)
		}
	})
	t.Run("not found", func(t *testing.T) {
		client, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Workflow Not Found"}`, "")
		if _, err := GetWorkflowTrace(t.Context(), client, WorkflowTraceInput{WorkflowID: 42}); err == nil || !strings.Contains(err.Error(), "GitLab Duo is on") {
			t.Errorf("GetWorkflowTrace() error = %v, want the not-found hint", err)
		}
	})
}

// TestListWorkflowTools_DecodesTheServiceAnswer asserts the query and that
// the tools and the evaluation dataset come back as the service sent them,
// and that no tools is an empty list.
func TestListWorkflowTools_DecodesTheServiceAnswer(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, `{"tools":[{"name":"read_file","description":"Read a file","inputSchema":"{}"},{"name":"bare"}],"evalDataset":["a"]}`, "")
	out, err := ListWorkflowTools(t.Context(), client, WorkflowToolListInput{WorkflowDefinition: "software_developer"})
	if err != nil {
		t.Fatalf("ListWorkflowTools() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, toolsRoute)
	if got.query.Get("workflow_definition") != "software_developer" {
		t.Errorf("query = %v, want workflow_definition", got.query)
	}
	want := []WorkflowToolOutput{
		{Name: "read_file", Description: "Read a file", Details: map[string]any{"inputSchema": "{}"}},
		{Name: "bare"},
	}
	if !reflect.DeepEqual(out.Tools, want) || out.EvalDataset == nil {
		t.Errorf("ListWorkflowTools() = %+v, want %+v and the dataset", out, want)
	}
	empty, _ := recordingClient(t, http.StatusOK, `{}`, "")
	out, err = ListWorkflowTools(t.Context(), empty, WorkflowToolListInput{})
	if err != nil || out.Tools == nil || len(out.Tools) != 0 {
		t.Errorf("ListWorkflowTools() = %+v, %v, want an empty list", out, err)
	}
}

// TestListAgentPrivileges_DecodesEveryPrivilege asserts the route and the
// privileges answered.
func TestListAgentPrivileges_DecodesEveryPrivilege(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, `{"all_privileges":[{"id":1,"name":"read_write_files","description":"Allow local filesystem read/write access","default_enabled":true}]}`, "")
	out, err := ListAgentPrivileges(t.Context(), client, AgentPrivilegeListInput{})
	if err != nil {
		t.Fatalf("ListAgentPrivileges() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, agentPrivilegesRoute)
	want := []AgentPrivilegeOutput{{ID: 1, Name: "read_write_files", Description: "Allow local filesystem read/write access", DefaultEnabled: true}}
	if !reflect.DeepEqual(out.AllPrivileges, want) {
		t.Errorf("AllPrivileges = %+v, want %+v", out.AllPrivileges, want)
	}
	empty, _ := recordingClient(t, http.StatusOK, `{}`, "")
	if out, _ = ListAgentPrivileges(t.Context(), empty, AgentPrivilegeListInput{}); out.AllPrivileges == nil {
		t.Error("AllPrivileges = nil, want an empty list")
	}
}

// TestUploadSessionFile_SendsTheImageAsMultipart asserts that the upload
// posts a multipart form to its route, from base64 content and from a local
// file, and decodes the file answered.
func TestUploadSessionFile_SendsTheImageAsMultipart(t *testing.T) {
	answer := `{"id":3,"workflow_id":42,"size":4,"content_type":"image/png","filename":"shot.png"}`
	client, got := recordingClient(t, http.StatusCreated, answer, "")
	out, err := UploadSessionFile(t.Context(), client, SessionFileUploadInput{
		WorkflowID: 42, Filename: "shot.png", ContentBase64: base64.StdEncoding.EncodeToString([]byte("\x89PNG")),
	})
	if err != nil {
		t.Fatalf("UploadSessionFile() error: %v", err)
	}
	assertSent(t, got, http.MethodPost, sessionFilesRoute)
	if !strings.HasPrefix(got.contentType, "multipart/form-data") || !strings.Contains(string(got.raw), `filename="shot.png"`) {
		t.Errorf("upload = %s %q, want a multipart form carrying shot.png", got.contentType, got.raw)
	}
	want := SessionFileOutput{ID: 3, WorkflowID: 42, Filename: "shot.png", ContentType: "image/png", Size: 4}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("UploadSessionFile() = %+v, want %+v", out, want)
	}
}

// TestUploadSessionFile_Refusals asserts each refusal made before a
// request, and GitLab's 404 with its hint.
func TestUploadSessionFile_Refusals(t *testing.T) {
	client, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Not found"}`, "")
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.png")
	cases := map[string]struct {
		in   SessionFileUploadInput
		want string
	}{
		"no workflow":  {in: SessionFileUploadInput{Filename: "a.png", ContentBase64: "AA=="}, want: "workflow_id"},
		"no filename":  {in: SessionFileUploadInput{WorkflowID: 42, ContentBase64: "AA=="}, want: "filename"},
		"no content":   {in: SessionFileUploadInput{WorkflowID: 42, Filename: "a.png"}, want: "content_base64"},
		"missing file": {in: SessionFileUploadInput{WorkflowID: 42, Filename: "a.png", FilePathLocal: missing}, want: "missing.png"},
		"not found":    {in: SessionFileUploadInput{WorkflowID: 42, Filename: "a.png", ContentBase64: "AA=="}, want: "session file"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := UploadSessionFile(t.Context(), client, tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("UploadSessionFile() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestUploadSessionFile_LocalFile reads the image from a local file.
func TestUploadSessionFile_LocalFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(path, []byte("\x89PNG"), 0o600); err != nil {
		t.Fatal(err)
	}
	client, got := recordingClient(t, http.StatusCreated, `{"id":3,"workflow_id":42}`, "")
	if _, err := UploadSessionFile(t.Context(), client, SessionFileUploadInput{WorkflowID: 42, Filename: "shot.png", FilePathLocal: path}); err != nil {
		t.Fatalf("UploadSessionFile() error: %v", err)
	}
	if !strings.Contains(string(got.raw), "\x89PNG") {
		t.Errorf("upload body = %q, want the file's bytes", got.raw)
	}
}

// TestGetSessionFile_DecodesTheBase64Contents asserts the route and that the
// data GitLab answers is kept as the base64 it is.
func TestGetSessionFile_DecodesTheBase64Contents(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, `{"id":3,"workflow_id":42,"size":4,"content_type":"image/png","filename":"shot.png","data":"iVBORw=="}`, "")
	out, err := GetSessionFile(t.Context(), client, SessionFileGetInput{WorkflowID: 42, FileID: 3})
	if err != nil {
		t.Fatalf("GetSessionFile() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, sessionFileRoute)
	if out.ContentBase64 != "iVBORw==" || out.Filename != "shot.png" {
		t.Errorf("GetSessionFile() = %+v, want the base64 data and the name", out)
	}
	for name, in := range map[string]SessionFileGetInput{"no workflow": {FileID: 3}, "no file": {WorkflowID: 42}} {
		t.Run(name, func(t *testing.T) {
			if _, refused := GetSessionFile(t.Context(), client, in); refused == nil {
				t.Error("GetSessionFile() error = nil, want it refused")
			}
		})
	}
}

// TestDownloadSessionFile_EncodesTheRawBytes asserts the route, the media
// type and that the raw body comes back base64-encoded with its size.
func TestDownloadSessionFile_EncodesTheRawBytes(t *testing.T) {
	client, got := recordingClient(t, http.StatusOK, "\x89PNG", "image/png")
	out, err := DownloadSessionFile(t.Context(), client, SessionFileDownloadInput{WorkflowID: 42, FileID: 3})
	if err != nil {
		t.Fatalf("DownloadSessionFile() error: %v", err)
	}
	assertSent(t, got, http.MethodGet, sessionFileRawRoute)
	want := SessionFileDownloadOutput{WorkflowID: 42, FileID: 3, ContentType: "image/png", ContentBase64: base64.StdEncoding.EncodeToString([]byte("\x89PNG")), SizeBytes: 4}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("DownloadSessionFile() = %+v, want %+v", out, want)
	}
	if _, err = DownloadSessionFile(t.Context(), client, SessionFileDownloadInput{WorkflowID: 42}); err == nil {
		t.Error("DownloadSessionFile() without file_id error = nil, want it refused")
	}
	gone, _ := recordingClient(t, http.StatusNotFound, `{"message":"404 Not found"}`, "")
	if _, err = DownloadSessionFile(t.Context(), gone, SessionFileDownloadInput{WorkflowID: 42, FileID: 3}); err == nil || !strings.Contains(err.Error(), "persistent_uploads") {
		t.Errorf("DownloadSessionFile() error = %v, want the flag named", err)
	}
}

// TestWorkflowError_NamesWhatToDoForEachStatus asserts the hint each status
// of a workflow refusal carries.
func TestWorkflowError_NamesWhatToDoForEachStatus(t *testing.T) {
	cases := map[string]struct {
		status int
		want   string
	}{
		"not found":     {status: http.StatusNotFound, want: "GitLab Duo is on"},
		"forbidden":     {status: http.StatusForbidden, want: "Duo seat"},
		"bad request":   {status: http.StatusBadRequest, want: "workflow_definition"},
		"unprocessable": {status: http.StatusUnprocessableEntity, want: "workflow_definition"},
		"conflict":      {status: http.StatusConflict, want: "already restarting"},
		"server error":  {status: http.StatusInternalServerError, want: "restart Duo workflow"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			client, _ := recordingClient(t, tc.status, `{"message":"refused"}`, "")
			_, err := RestartWorkflow(t.Context(), client, WorkflowRestartInput{WorkflowID: 42})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("RestartWorkflow() error = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// TestEveryAction_GitLabRefusal_IsReturned asserts that each action hands
// back the error of an answer GitLab refused, rather than a zero output.
func TestEveryAction_GitLabRefusal_IsReturned(t *testing.T) {
	client, _ := recordingClient(t, http.StatusInternalServerError, `{"message":"boom"}`, "")
	approved := true
	calls := map[string]func() error{
		"workflow_create": func() error {
			_, err := CreateWorkflow(t.Context(), client, WorkflowCreateInput{Goal: "g"})
			return err
		},
		"workflow_resume": func() error {
			_, err := ResumeWorkflow(t.Context(), client, WorkflowResumeInput{WorkflowID: 42, HumanApproval: &approved})
			return err
		},
		"workflow_tool_list": func() error { _, err := ListWorkflowTools(t.Context(), client, WorkflowToolListInput{}); return err },
		"agent_privilege_list": func() error {
			_, err := ListAgentPrivileges(t.Context(), client, AgentPrivilegeListInput{})
			return err
		},
		"session_file_upload": func() error {
			_, err := UploadSessionFile(t.Context(), client, SessionFileUploadInput{WorkflowID: 42, Filename: "a.png", ContentBase64: "AA=="})
			return err
		},
		"session_file_get": func() error {
			_, err := GetSessionFile(t.Context(), client, SessionFileGetInput{WorkflowID: 42, FileID: 3})
			return err
		},
		"agent_identity_register": func() error {
			_, err := RegisterAgentIdentity(t.Context(), client, AgentIdentityRegisterInput{ProjectID: "g/p", AgentType: "codex", MachineFingerprint: fingerprint})
			return err
		},
		"agent_session_create": func() error {
			_, err := CreateAgentSession(t.Context(), client, AgentSessionCreateInput{ProjectID: "g/p", AgentIdentityID: 3, AgentType: "codex", SyncType: "hook"})
			return err
		},
		"agent_audit_event_create": func() error {
			_, err := IngestAgentAuditEvents(t.Context(), client, AgentAuditEventCreateInput{ProjectID: "g/p", SessionID: 7, Events: []AuditEventInput{{EventName: "x", CloudEventID: cloudEventID, OccurredAt: "2026-06-17T00:00:00Z"}}})
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(); err == nil || !strings.Contains(err.Error(), "boom") {
				t.Errorf("error = %v, want GitLab's message", err)
			}
		})
	}
}

// TestUploadSessionFile_CancelledContext_SendsNothing asserts that an
// upload whose context ended sends nothing.
func TestUploadSessionFile_CancelledContext_SendsNothing(t *testing.T) {
	client, got := recordingClient(t, http.StatusCreated, `{}`, "")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := UploadSessionFile(ctx, client, SessionFileUploadInput{WorkflowID: 42, Filename: "a.png", ContentBase64: "AA=="}); !errors.Is(err, context.Canceled) {
		t.Errorf("UploadSessionFile() error = %v, want context.Canceled", err)
	}
	if got.method != "" {
		t.Errorf("a request reached the mock: %s %s", got.method, got.path)
	}
}

// TestUploadSessionFile_UnreadablePath_IsRefused drives the one way
// UploadRequest refuses a request, a path it cannot read.
func TestUploadSessionFile_UnreadablePath_IsRefused(t *testing.T) {
	client, _ := recordingClient(t, http.StatusCreated, `{}`, "")
	if _, err := uploadSessionFile(t.Context(), client, "%zz", strings.NewReader("x"), "a.png"); err == nil || !strings.Contains(err.Error(), opUploadSessionFile) {
		t.Errorf("uploadSessionFile() error = %v, want the operation named", err)
	}
}

// TestDownloadCeilings_SayHowToGetLess asserts that a body a response
// ceiling stopped is refused with the way out: one thread of a trace, the
// direct download of a file.
func TestDownloadCeilings_SayHowToGetLess(t *testing.T) {
	if err := traceError(opTraceWorkflow, gitlabclient.ErrResponseTooLarge); !strings.Contains(err.Error(), "thread") {
		t.Errorf("traceError() = %v, want the thread hint", err)
	}
	if err := sessionFileError(opDownloadSessionFile, gitlabclient.ErrResponseTooLarge); !strings.Contains(err.Error(), "directly") {
		t.Errorf("sessionFileError() = %v, want the direct download named", err)
	}
}

// TestDownloadSessionFile_Ceiling_IsTheLargestFileReturned asserts that a file
// of exactly the size one response carries comes back whole, and one a byte
// over it is refused with the direct download named.
func TestDownloadSessionFile_Ceiling_IsTheLargestFileReturned(t *testing.T) {
	for name, over := range map[string]int{"at the ceiling": 0, "one byte over": 1} {
		t.Run(name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(make([]byte, toolutil.MaxDownloadBytes+over))
			}))
			out, err := DownloadSessionFile(t.Context(), client, SessionFileDownloadInput{WorkflowID: 42, FileID: 3})
			if over == 0 {
				if err != nil || out.SizeBytes != toolutil.MaxDownloadBytes {
					t.Fatalf("DownloadSessionFile() = %d bytes, %v, want the whole file", out.SizeBytes, err)
				}
				return
			}
			if !toolutil.IsDownloadTooLarge(err) || !strings.Contains(err.Error(), "directly") {
				t.Fatalf("DownloadSessionFile() = %d bytes, %v, want the ceiling's refusal", out.SizeBytes, err)
			}
		})
	}
}

// TestToWorkflowOutput_AbsentListsAreEmpty asserts that a flow answered
// without its privilege lists carries empty lists, not null.
func TestToWorkflowOutput_AbsentListsAreEmpty(t *testing.T) {
	out := toWorkflowOutput(&workflowResponse{ID: 1})
	if out.AgentPrivileges == nil || out.AgentPrivilegesNames == nil || out.PreApprovedAgentPrivileges == nil || out.PreApprovedAgentPrivilegesNames == nil || out.Workload != nil {
		t.Errorf("toWorkflowOutput() = %+v, want empty lists and no workload", out)
	}
}

// TestSubset_TreatsNoGrantAsEveryPrivilege asserts that pre-approved
// privileges are judged against the granted ones, that a grant left out leaves
// the judgment to GitLab, whose defaults this server does not know, and that an
// empty one grants nothing to pre-approve.
func TestSubset_TreatsNoGrantAsEveryPrivilege(t *testing.T) {
	cases := map[string]struct {
		part, whole []int64
		want        bool
	}{
		"no grant":                        {part: []int64{9}, whole: nil, want: true},
		"inside":                          {part: []int64{1}, whole: []int64{1, 2}, want: true},
		"outside":                         {part: []int64{3}, whole: []int64{1, 2}, want: false},
		"empty part":                      {part: nil, whole: []int64{1}, want: true},
		"none granted, one pre-approved":  {part: []int64{1}, whole: []int64{}, want: false},
		"none granted, none pre-approved": {part: []int64{}, whole: []int64{}, want: true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := subset(tc.part, tc.whole); got != tc.want {
				t.Errorf("subset(%v, %v) = %v, want %v", tc.part, tc.whole, got, tc.want)
			}
		})
	}
}
