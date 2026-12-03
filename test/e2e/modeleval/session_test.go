// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// session_test.go covers the shape a run asks for, which is offline: a
// ServerConfig is a value, and whether the right one is built decides which
// server the whole run is measured against.
//
// It also opens real sessions, offline: the harness starts the stand-in under
// testdata/standin in place of the server, against a GitLab that is never
// asked anything, so the half of this package that turns a session into what
// a model is shown and what the record keeps runs on every push.

package modeleval

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// standinToken is the credential the stand-in sessions run with; nothing
// checks it.
const standinToken = "glpat-modeleval-standin"

// standinBuildTimeout bounds the one build of the stand-in a test binary
// makes.
const standinBuildTimeout = 3 * time.Minute

// The stand-in is built once per test binary, into a directory removed by the
// harness's exit hook: the sessions it serves are pooled and outlive the test
// that first asked for them.
var standin struct {
	once sync.Once
	path string
	err  error
}

// standinBinary returns the path of the stand-in, building it on the first
// call.
func standinBinary(t *testing.T) string {
	t.Helper()
	standin.once.Do(func() {
		// Not t.TempDir: the directory is shared by every test in the binary,
		// and the first test to arrive would own one removed when it ended.
		dir, err := os.MkdirTemp("", "modeleval-standin") //nolint:usetesting // shared by every test, removed at exit
		if err != nil {
			standin.err = err
			return
		}
		// The removal is best effort: on Windows a binary still running
		// cannot be deleted, and a temporary directory left behind is not a
		// reason to fail the run.
		harness.AtExit(func() error {
			_ = os.RemoveAll(dir)
			return nil
		})
		path := filepath.Join(dir, "standin")
		if runtime.GOOS == "windows" {
			path += ".exe"
		}
		ctx, cancel := context.WithTimeout(context.Background(), standinBuildTimeout)
		defer cancel()
		// #nosec G204 -- the arguments are constants and a path this function made.
		out, err := exec.CommandContext(ctx, "go", "build", "-o", path, "./testdata/standin").CombinedOutput()
		if err != nil {
			standin.err = err
			standin.path = string(out)
			return
		}
		standin.path = path
	})
	if standin.err != nil {
		t.Fatalf("building testdata/standin: %v\n%s", standin.err, standin.path)
	}
	return standin.path
}

// standinEnv is a detached Env whose sessions run the stand-in, against a
// GitLab that fails the test if anything asks it something: a session on the
// stand-in has no reason to reach the instance.
func standinEnv(t *testing.T) *harness.Env {
	t.Helper()
	binary := standinBinary(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the stand-in session asked GitLab %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	client, err := gitlabclient.NewClientWithToken(server.URL, standinToken, false)
	if err != nil {
		t.Fatalf("building a client for the unasked GitLab: %v", err)
	}
	return harness.NewDetachedWith(t, client, harness.Detached{
		Runtime:  harness.Runtime{Version: "19.6.0", Enterprise: true, Username: "root", UserID: 1, Scopes: []string{"api"}},
		Settings: map[string]string{"E2E_SERVER_BINARY": binary, "GITLAB_TOKEN": standinToken},
		// The stand-in exports no spans, so a session left with telemetry on
		// would wait the flush's whole budget for one before saying so.
		WithoutTelemetry: true,
	})
}

// executeCall is a model call of the stand-in's execute tool naming action.
func executeCall(action string) harness.ModelCall {
	return harness.ModelCall{Tool: "gitlab_execute_action", Arguments: json.RawMessage(`{"action":"` + action + `"}`)}
}

// TestModelTools_StandInSession_ShowsTheModelTheServedToolsOnce opens the
// dynamic session of a run on the stand-in and reads what a model is shown:
// the two tools the surface serves, each with the schema it published, read
// from the session once however often the cache is asked.
func TestModelTools_StandInSession_ShowsTheModelTheServedToolsOnce(t *testing.T) {
	session := openSession(standinEnv(t), runConfig{}, harness.SurfaceDynamic)
	cache := newToolCache()

	first, err := cache.Tools(session)
	if err != nil {
		t.Fatalf("Tools() error = %v, want nil", err)
	}
	second, err := cache.Tools(session)
	if err != nil {
		t.Fatalf("Tools() the second time error = %v, want nil", err)
	}

	names := make([]string, 0, len(first))
	for _, tool := range first {
		names = append(names, tool.Name)
		if !strings.Contains(string(tool.Schema), `"type":"object"`) {
			t.Errorf("tool %s carries schema %s, want the object it published", tool.Name, tool.Schema)
		}
	}
	if strings.Join(names, ",") != "gitlab_find_action,gitlab_execute_action" && strings.Join(names, ",") != "gitlab_execute_action,gitlab_find_action" {
		t.Errorf("the model is shown %v, want the dynamic surface's two tools", names)
	}
	if len(second) != len(first) || len(first) == 0 || &second[0] != &first[0] {
		t.Error("the second ask read the session again instead of answering from the cache")
	}
}

// TestSendThrough_StandInSession_RecordsTheCallAndWhatTheServerAnswered sends
// one model call through a conversation's dispatch: the line it records names
// the call's position, the tool, the action the runner read and the text the
// server answered, which is also what goes back to the model.
func TestSendThrough_StandInSession_RecordsTheCallAndWhatTheServerAnswered(t *testing.T) {
	env := standinEnv(t)
	session := openSession(env, runConfig{}, harness.SurfaceDynamic)

	answer, line := sendThrough(session)(env.Ctx, callPosition{Attempt: "attempt-1", Turn: 2, Index: 3},
		executeCall("issue.list"), "issue.list")

	if answer.Err != nil || !strings.Contains(answer.Text, "issue.list") {
		t.Fatalf("the server answered %+v, want the stand-in's text naming the action", answer)
	}
	cases := []struct {
		name      string
		got, want any
	}{
		{name: "attempt", got: line.Attempt, want: "attempt-1"},
		{name: "turn", got: line.Turn, want: 2},
		{name: "index", got: line.Index, want: 3},
		{name: "tool", got: line.Tool, want: "gitlab_execute_action"},
		{name: "requested", got: line.RequestedAction, want: "issue.list"},
		{name: "text", got: line.Text, want: answer.Text},
		{name: "structured", got: string(line.Result), want: `{"action":"issue.list","tool":"gitlab_execute_action"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("the line's %s = %v, want %v", tc.name, tc.got, tc.want)
			}
		})
	}
}

// TestScriptedSessions_StandIn_OpenOnceAndAnswerOnlyWhileAnAttemptLendsAnswers
// opens the scripted session of one surface and model on the stand-in and has
// the server ask a question three times: before an attempt lends its answers,
// while it does, and after it took them back. Only the middle one is answered
// with the attempt's answer; the others are declined.
func TestScriptedSessions_StandIn_OpenOnceAndAnswerOnlyWhileAnAttemptLendsAnswers(t *testing.T) {
	env := standinEnv(t)
	sessions := newScriptedSessions()

	scripted, err := sessions.Open(env, runConfig{}, harness.SurfaceDynamic, "fake:perfect")
	if err != nil {
		t.Fatalf("Open() error = %v, want nil", err)
	}
	again, err := sessions.Open(env, runConfig{}, harness.SurfaceDynamic, "fake:perfect")
	if err != nil || again != scripted {
		t.Fatalf("Open() the second time = %p, %v; want the session already open", again, err)
	}
	if found, open := sessions.Lookup(harness.SurfaceDynamic, "fake:perfect"); !open || found != scripted {
		t.Errorf("Lookup() = %p, %t; want the session Open returned", found, open)
	}
	if _, open := sessions.Lookup(harness.SurfaceMeta, "fake:perfect"); open {
		t.Error("Lookup() found a session for a surface nobody opened")
	}
	if len(scripted.Tools()) != 2 {
		t.Errorf("the scripted session shows %d tools, want the dynamic surface's two", len(scripted.Tools()))
	}

	ask := func() string {
		t.Helper()
		answer := scripted.Session().CallAsModel(env.Ctx, executeCall("standin.elicit"))
		if answer.Err != nil {
			t.Errorf("the elicitation call failed: %v (%s)", answer.Err, answer.Outcome)
		}
		return answer.Text
	}
	if got := ask(); !strings.Contains(got, "decline") {
		t.Errorf("before any attempt the question was answered %q, want it declined", got)
	}
	release := scripted.lend(func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm": true}}, nil
	})
	if got := ask(); !strings.Contains(got, "accept") {
		t.Errorf("during the attempt the question was answered %q, want the attempt's accept", got)
	}
	release()
	if got := ask(); !strings.Contains(got, "decline") {
		t.Errorf("after the attempt the question was answered %q, want it declined", got)
	}
}

// TestRecorder_StandInSession_DescribesTheRunAndTheSessionOnce fills a
// recorder the way a run does: the configuration, the instance from the first
// Env, and the session from the first attempt on it, which a second attempt
// on the same session is handed back rather than recorded again.
func TestRecorder_StandInSession_DescribesTheRunAndTheSessionOnce(t *testing.T) {
	env := standinEnv(t)
	session := openSession(env, runConfig{}, harness.SurfaceDynamic)
	rec := newRecorder()

	rec.describeRun(runConfig{BudgetUSD: 5, Repeat: 2}, nil, nil)
	rec.noteRuntime(env)
	rec.noteRuntime(env)
	line := rec.describeSession(session, runConfig{})
	again := rec.describeSession(session, runConfig{})

	run := rec.runLine()
	if run.BudgetUSD != 5 || run.Repeat != 2 || run.RunID != env.RunID() || run.Edition != "enterprise" || run.GitLabVersion != "19.6.0" {
		t.Errorf("runLine() = %+v, want the configuration and the instance the Env reported", run)
	}
	if again != line || line.Label != session.Label() || line.Surface != "dynamic" || line.ServedTools != 2 {
		t.Errorf("describeSession() = %+v (again %p), want one line for the dynamic session serving two tools", line, again)
	}
	if strings.Join(line.TokenScopes, ",") != "api" {
		t.Errorf("the session line carries scopes %v, want the run credential's", line.TokenScopes)
	}
}

// TestServerShape_TheRunsConfiguration_ReachesEveryFieldTheBinaryReads checks
// that each setting arrives at the server.
//
// The schema mode is the one that had nowhere to arrive until this rebuild:
// every session ran on the default, so on the meta surface nothing could ever
// have measured a model that was shown parameter names.
func TestServerShape_TheRunsConfiguration_ReachesEveryFieldTheBinaryReads(t *testing.T) {
	shape := serverShape(runConfig{
		Mode:            harness.ModeSafe,
		Tier:            harness.TierUltimate,
		MetaParamSchema: harness.MetaParamSchemaFull,
	}, harness.SurfaceMeta)

	cases := []struct {
		name string
		got  string
		want string
	}{
		{name: "surface", got: shape.Surface.String(), want: harness.SurfaceMeta.String()},
		{name: "mode", got: shape.Mode.String(), want: harness.ModeSafe.String()},
		{name: "tier", got: shape.Tier.String(), want: harness.TierUltimate.String()},
		{name: "schema", got: shape.MetaParamSchema.String(), want: harness.MetaParamSchemaFull.String()},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.got != testCase.want {
				t.Errorf("%s = %q, want %q", testCase.name, testCase.got, testCase.want)
			}
		})
	}
}

// TestServerShape_NothingAsked_LeavesTheBinaryItsOwnDefaults checks that a run
// that named no mode, tier or schema asks the server for nothing.
//
// Each of the three empty values means "decide for yourself" to the harness,
// and that is the measurement the baseline rows are: the catalog a deployment
// is served, from the license the credential can read, with the schemas the
// child publishes by default.
func TestServerShape_NothingAsked_LeavesTheBinaryItsOwnDefaults(t *testing.T) {
	shape := serverShape(runConfig{}, harness.SurfaceDynamic)

	if shape.Mode != "" {
		t.Errorf("Mode = %q, want empty", shape.Mode)
	}
	if shape.Tier != harness.TierDetect {
		t.Errorf("Tier = %q, want no pin", shape.Tier)
	}
	if shape.MetaParamSchema != harness.MetaParamSchemaDefault {
		t.Errorf("MetaParamSchema = %q, want the child's own default", shape.MetaParamSchema)
	}
	if shape.Token != "" {
		t.Errorf("Token = %q, want empty: the run's own credential, since a narrowed one would be a "+
			"different catalog from the one the row names", shape.Token)
	}
	if len(shape.ExcludeTools) != 0 {
		t.Errorf("ExcludeTools = %v, want none", shape.ExcludeTools)
	}
}
