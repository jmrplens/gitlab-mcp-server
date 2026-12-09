// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// worlds_test.go is the offline half of the join between the corpus and the
// fixture library.
//
// What it can check without a GitLab is the shape of the join: that every
// recipe a case names has a builder, that no builder exists for a recipe
// nothing names, that every recipe has been triaged into exactly one of the
// two verification tables, and that the fact comparison BuildWorld runs at run
// time says the right thing about the three ways a builder can disagree with
// the corpus.
//
// What it cannot check offline is the one thing a reader most wants: that each
// builder really produces the facts its recipe promises. Producing a fact
// means creating an object on a GitLab, so that comparison lives inside
// BuildWorld and fails the test that asked for the world. The check itself is
// a pure function, and it is driven here.

package modeleval

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// TestWorlds_EveryRecipeTheCorpusNamesHasABuilder is the join in the direction
// that breaks a run: a case whose world nothing can raise would be sent to a
// model with a prompt full of render errors, or skipped silently.
func TestWorlds_EveryRecipeTheCorpusNamesHasABuilder(t *testing.T) {
	for _, recipe := range modelcorpus.Recipes() {
		t.Run(string(recipe), func(t *testing.T) {
			if _, known := builders[recipe]; !known {
				t.Errorf("the corpus names recipe %q and this package has no builder for it", recipe)
			}
		})
	}
}

// TestWorlds_EveryBuilderIsNamedByTheCorpus is the other direction: a builder
// for a recipe no case names is a world nobody asked for, and it goes stale
// where nothing reads it.
func TestWorlds_EveryBuilderIsNamedByTheCorpus(t *testing.T) {
	named := map[modelcorpus.Recipe]bool{}
	for _, recipe := range modelcorpus.Recipes() {
		named[recipe] = true
	}
	for _, recipe := range Recipes() {
		t.Run(string(recipe), func(t *testing.T) {
			if !named[recipe] {
				t.Errorf("this package builds recipe %q, which the corpus does not name", recipe)
			}
		})
	}
}

// TestWorlds_EveryRecipeIsTriagedForVerification holds the two verification
// tables to a partition of the corpus's recipes.
//
// It is the gate the verification judgement rests on: a recipe added to the
// corpus cannot reach a run without somebody deciding whether its world can be
// read back, and a recipe whose cases changed cannot keep a stale Verify
// without the reason beside it being edited.
func TestWorlds_EveryRecipeIsTriagedForVerification(t *testing.T) {
	for _, recipe := range modelcorpus.Recipes() {
		t.Run(string(recipe), func(t *testing.T) {
			assertion, verified := verifiedRecipes[recipe]
			reason, unverified := unverifiedRecipes[recipe]
			switch {
			case verified && unverified:
				t.Errorf("recipe %q is in both verification tables: %q and %q", recipe, assertion, reason)
			case !verified && !unverified:
				t.Errorf("recipe %q is in neither verification table: say what its Verify asserts, or why it has none", recipe)
			case verified && assertion == "":
				t.Errorf("recipe %q is declared verified and says nothing about what its Verify asserts", recipe)
			case unverified && reason == "":
				t.Errorf("recipe %q is declared unverified and gives no reason", recipe)
			}
		})
	}
}

// TestWorlds_AVerificationTableEntryNamesARecipeTheCorpusHas refuses a stale
// declaration, which is the rule every declaration table in this repository is
// held to: an entry that describes nothing is worse than no entry, because a
// reader counts it.
func TestWorlds_AVerificationTableEntryNamesARecipeTheCorpusHas(t *testing.T) {
	named := map[modelcorpus.Recipe]bool{}
	for _, recipe := range modelcorpus.Recipes() {
		named[recipe] = true
	}
	tables := map[string]map[modelcorpus.Recipe]string{
		"verified":   verifiedRecipes,
		"unverified": unverifiedRecipes,
	}
	for label, table := range tables {
		for recipe := range table {
			t.Run(label+"/"+string(recipe), func(t *testing.T) {
				if !named[recipe] {
					t.Errorf("the %s table names recipe %q, which the corpus does not have", label, recipe)
				}
			})
		}
	}
}

// TestWorlds_InteractiveRecipesAreTheOnesWhoseCasesElicit pins the one
// property the runner reads before it opens an Env.
//
// It is asserted as a set rather than derived, because deriving it would mean
// reading the keys, which this package may not do: which cases drive an
// interactive flow is in the answer, not in the stimulus. The set is small and
// a new interactive case is a deliberate act, so a list that has to be edited
// beside it is the honest shape.
func TestWorlds_InteractiveRecipesAreTheOnesWhoseCasesElicit(t *testing.T) {
	wantInteractive := map[modelcorpus.Recipe]bool{
		modelcorpus.RecipeWorld:              true,
		modelcorpus.RecipeProject:            true,
		modelcorpus.RecipeMergeRequestSource: true,
	}
	for _, recipe := range modelcorpus.Recipes() {
		t.Run(string(recipe), func(t *testing.T) {
			if got := Interactive(recipe); got != wantInteractive[recipe] {
				t.Errorf("Interactive(%q) = %t, want %t", recipe, got, wantInteractive[recipe])
			}
		})
	}
}

// TestFactsProblem_Disagreements names each of the three ways a builder can
// disagree with the corpus, which is the check BuildWorld runs against every
// world it raises and the one this file cannot run per recipe.
func TestFactsProblem_Disagreements(t *testing.T) {
	promised, known := modelcorpus.Facts(modelcorpus.RecipeSnippet)
	if !known || len(promised) == 0 {
		t.Fatalf("the corpus promises nothing for the snippet recipe: %v", promised)
	}
	complete := map[string][]string{}
	for _, key := range promised {
		complete[key] = []string{"a value"}
	}

	cases := []struct {
		name    string
		recipe  modelcorpus.Recipe
		facts   map[string][]string
		wantHas string
	}{
		{name: "agreed", recipe: modelcorpus.RecipeSnippet, facts: complete},
		{
			name: "missing", recipe: modelcorpus.RecipeSnippet, facts: map[string][]string{},
			wantHas: "produces nothing for " + promised[0],
		},
		{
			name:   "empty is missing",
			recipe: modelcorpus.RecipeSnippet,
			facts:  map[string][]string{promised[0]: {}},

			wantHas: "produces nothing for " + promised[0],
		},
		{
			name:   "surplus",
			recipe: modelcorpus.RecipeSnippet,
			facts:  with(complete, map[string][]string{"invented_key": {"a value"}}),

			wantHas: "produces invented_key, which it does not promise",
		},
		{
			name:    "missing and surplus",
			recipe:  modelcorpus.RecipeSnippet,
			facts:   map[string][]string{"invented_key": {"a value"}},
			wantHas: "and produces invented_key",
		},
		{
			name:    "unknown recipe",
			recipe:  "no-such-recipe",
			facts:   complete,
			wantHas: "the corpus names no such recipe",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := factsProblem(tc.recipe, tc.facts)
			if tc.wantHas == "" {
				if got != "" {
					t.Errorf("factsProblem() = %q, want no problem", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantHas) {
				t.Errorf("factsProblem() = %q, want it to mention %q", got, tc.wantHas)
			}
		})
	}
}

// TestWith_MergesWithoutTouchingWhatItWasGiven pins the property every builder
// composes its facts on: a recipe that merged into the map another recipe was
// handed would change that recipe's world too.
func TestWith_MergesWithoutTouchingWhatItWasGiven(t *testing.T) {
	base := map[string][]string{"a": {"1"}}
	merged := with(base, map[string][]string{"b": {"2"}})

	if len(base) != 1 {
		t.Errorf("with() wrote into the map it was given: %v", base)
	}
	if len(merged) != 2 || merged["a"][0] != "1" || merged["b"][0] != "2" {
		t.Errorf("with() = %v, want both entries", merged)
	}
}

// TestElicitedValue_AnswersEachKindOfProperty covers the responder's three
// decisions: a confirmation is accepted, a choice takes the first option the
// server offered, and the fields that name what is being created take the
// attempt's own unique name.
func TestElicitedValue_AnswersEachKindOfProperty(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		property map[string]any
		want     any
	}{
		{name: "confirmation", key: "confirmed", want: true},
		{
			name: "choice", key: "selection",
			property: map[string]any{"enum": []any{"first", "second"}}, want: "first",
		},
		{name: "choice with no options", key: "selection", want: "default"},
		{name: "choice from an empty list", key: "selection", property: map[string]any{"enum": []any{}}, want: "default"},
		{name: "name", key: "name", want: "unique-name"},
		{name: "title", key: "title", want: "unique-name"},
		{name: "description", key: "description", want: "Created by the model evaluation's scripted elicitation responder"},
		{name: "anything else", key: "labels", want: "e2e-labels"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := elicitedValue(tc.key, tc.property, "unique-name"); got != tc.want {
				t.Errorf("elicitedValue(%q) = %v, want %v", tc.key, got, tc.want)
			}
		})
	}
}

// TestElicitedContent_TheWorldAnswersBeforeTheSchemaDoes is the property the
// two interactive flows that name existing objects depend on: a source branch
// and a tag are things GitLab already holds, and an answer invented from the
// schema is one GitLab refuses. The unique name still answers everything the
// world says nothing about.
func TestElicitedContent_TheWorldAnswersBeforeTheSchemaDoes(t *testing.T) {
	request := elicitRequestFor("source_branch", "target_branch", "title", "confirmed")
	fromTheWorld := map[string]string{"source_branch": "feature/eval", "target_branch": "main"}

	content := elicitedContent(request, "unique-name", fromTheWorld)

	want := map[string]any{
		"source_branch": "feature/eval",
		"target_branch": "main",
		"title":         "unique-name",
		"confirmed":     true,
	}
	if !maps.Equal(content, want) {
		t.Errorf("elicitedContent() = %v, want %v", content, want)
	}
}

// TestElicitedContent_NothingToAnswer covers the five shapes a request can
// have that name no property this responder can fill, each of which is an
// empty answer rather than a panic.
func TestElicitedContent_NothingToAnswer(t *testing.T) {
	cases := []struct {
		name    string
		request *mcp.ElicitRequest
	}{
		{name: "no request"},
		{name: "no params", request: &mcp.ElicitRequest{}},
		{
			name:    "a schema that is not an object",
			request: &mcp.ElicitRequest{Params: &mcp.ElicitParams{RequestedSchema: "not a schema"}},
		},
		{
			name: "an object with no properties",
			request: &mcp.ElicitRequest{Params: &mcp.ElicitParams{
				RequestedSchema: map[string]any{"type": "object"},
			}},
		},
		{
			name: "a property that is not an object",
			request: &mcp.ElicitRequest{Params: &mcp.ElicitParams{
				RequestedSchema: map[string]any{"properties": map[string]any{"title": "not a property"}},
			}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if content := elicitedContent(tc.request, "unique-name", nil); len(content) != 0 {
				t.Errorf("elicitedContent() = %v, want nothing", content)
			}
		})
	}
}

// TestElicitationResponder_Accepts checks the one thing the responder adds to
// the content: every elicitation of an evaluation attempt is accepted, since a
// declined one would report the flow as refused by the user.
func TestElicitationResponder_Accepts(t *testing.T) {
	respond := elicitationResponder("unique-name", map[string]string{"tag_name": "v1.2.3"})

	result, err := respond(t.Context(), elicitRequestFor("tag_name"))
	if err != nil {
		t.Fatalf("the responder returned an error: %v", err)
	}
	if result.Action != "accept" {
		t.Errorf("the responder answered %q, want accept", result.Action)
	}
	if result.Content["tag_name"] != "v1.2.3" {
		t.Errorf("the responder answered tag_name = %v, want the world's tag", result.Content["tag_name"])
	}
}

// elicitRequestFor builds the request a flow asking for these properties
// sends, which is the shape the wizard's own schema has: an object whose
// properties are strings.
func elicitRequestFor(keys ...string) *mcp.ElicitRequest {
	properties := map[string]any{}
	for _, key := range keys {
		properties[key] = map[string]any{"type": "string"}
	}
	return &mcp.ElicitRequest{Params: &mcp.ElicitParams{
		RequestedSchema: map[string]any{"type": "object", "properties": properties},
	}}
}

// TestStillThere_Verdicts covers the helper every predicate-backed
// verification is written through: the object being gone is the case having
// done its work, the object being there is the failure, and a read that could
// not be made is neither.
func TestStillThere_Verdicts(t *testing.T) {
	cases := []struct {
		name    string
		present bool
		err     error
		wantHas string
	}{
		{name: "gone"},
		{name: "still there", present: true, wantHas: "the tag is still there"},
		{name: "unreadable", err: errors.New("403 Forbidden"), wantHas: "403 Forbidden"},
		{
			name:    "unreadable and reported present",
			present: true, err: errors.New("403 Forbidden"),
			wantHas: "403 Forbidden",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := stillThere("the tag", tc.present, tc.err)
			assertVerdict(t, "stillThere", err, tc.wantHas)
		})
	}
}

// TestRemoved_Verdicts covers the same three verdicts read off a plain GitLab
// read rather than off a predicate.
func TestRemoved_Verdicts(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		wantHas string
	}{
		{name: "gone", err: gl.ErrNotFound},
		{name: "gone, as a response", err: statusError(http.StatusNotFound, "404 Release Not Found")},
		{name: "still there", wantHas: "the release is still there"},
		{
			name:    "unreadable",
			err:     statusError(http.StatusForbidden, "403 Forbidden"),
			wantHas: "reading the release back",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := removed("the release", tc.err)
			assertVerdict(t, "removed", err, tc.wantHas)
		})
	}
}

// statusError builds the structured error client-go returns for an HTTP
// refusal, with the request a real one carries so its message formats.
func statusError(code int, message string) error {
	request := &http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Scheme: "https", Host: "gitlab.example", Path: "/api/v4/projects/1"},
	}
	return &gl.ErrorResponse{
		Response: &http.Response{StatusCode: code, Request: request},
		Message:  message,
	}
}

// sentCommit is the part of a commit request the configuration test reads.
type sentCommit struct {
	Branch        string `json:"branch"`
	CommitMessage string `json:"commit_message"`
	Actions       []struct {
		Action   string `json:"action"`
		FilePath string `json:"file_path"`
		Content  string `json:"content"`
	} `json:"actions"`
}

// commitRecorder is a GitLab that answers every commit to one project and
// records what each carried. It answers anything else 404 and fails the test,
// off the test goroutine, with Errorf.
func commitRecorder(t *testing.T, projectID int64) (*gitlabclient.Client, func() []sentCommit) {
	t.Helper()
	var (
		mu   sync.Mutex
		sent []sentCommit
	)
	commitsPath := "/api/v4/projects/" + strconv.FormatInt(projectID, 10) + "/repository/commits"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != commitsPath {
			t.Errorf("unexpected %s %s, want only commits to project %d", r.Method, r.URL.Path, projectID)
			http.NotFound(w, r)
			return
		}
		var commit sentCommit
		if err := json.NewDecoder(r.Body).Decode(&commit); err != nil {
			t.Errorf("decoding the commit request: %v", err)
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		sent = append(sent, commit)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"0123456789abcdef","short_id":"01234567"}`))
	}))
	t.Cleanup(server.Close)
	client, err := gitlabclient.NewClientWithTokenRetries(server.URL, "glpat-modeleval-stub", false, true)
	if err != nil {
		t.Fatalf("building a client for the stub: %v", err)
	}
	return client, func() []sentCommit {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(sent)
	}
}

// TestCIConfiguration_EachWorldConfiguration_CommitsWithTheSkipMarker drives
// the two configuration commits the worlds make against a stub GitLab and
// holds each to one commit of its configuration on the default branch, under
// a message carrying fixture.SkipCIMarker, so the push records a skipped
// pipeline and the pipeline a world creates is the only one that runs a job.
// The fixture package pins the marker to GitLab's own reading of it.
func TestCIConfiguration_EachWorldConfiguration_CommitsWithTheSkipMarker(t *testing.T) {
	cases := []struct {
		name   string
		commit func(*harness.Env, fixture.Project)
		yaml   string
	}{
		{name: "the plain configuration", commit: ciConfiguration, yaml: fixture.CIYAML},
		{name: "the manual job configuration", commit: manualJobConfiguration, yaml: fixture.ManualJobCIYAML},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const projectID = 7
			client, sent := commitRecorder(t, projectID)
			tc.commit(harness.NewDetached(t, client), fixture.Project{ID: projectID, DefaultBranch: "main"})

			commits := sent()
			if len(commits) != 1 {
				t.Fatalf("the world made %d commits, want the one of its configuration", len(commits))
			}
			commit := commits[0]
			if commit.Branch != "main" {
				t.Errorf("the configuration was committed to %q, want the default branch", commit.Branch)
			}
			if !strings.Contains(commit.CommitMessage, fixture.SkipCIMarker) {
				t.Errorf("the configuration was committed with the message %q, want it to carry %s so the push runs no pipeline beside the world's",
					commit.CommitMessage, fixture.SkipCIMarker)
			}
			if len(commit.Actions) != 1 || commit.Actions[0].Action != "create" ||
				commit.Actions[0].FilePath != fixture.CIFilePath || commit.Actions[0].Content != tc.yaml {
				t.Errorf("the commit carried %+v, want one create of %s with the world's configuration", commit.Actions, fixture.CIFilePath)
			}
		})
	}
}

// assertVerdict holds one verification verdict to what it should say: nothing
// when the change happened, and a message naming the reason otherwise.
func assertVerdict(t *testing.T, helper string, err error, wantHas string) {
	t.Helper()
	if wantHas == "" {
		if err != nil {
			t.Errorf("%s() = %v, want no verdict", helper, err)
		}
		return
	}
	if err == nil {
		t.Fatalf("%s() reported nothing, want a verdict mentioning %q", helper, wantHas)
	}
	if !strings.Contains(err.Error(), wantHas) {
		t.Errorf("%s() = %v, want it to mention %q", helper, err, wantHas)
	}
}

// buildWorldFatalEnv names the broken builder [TestBuildWorld_BrokenBuilder_RunsInAChildProcess]
// builds with, and is set only by a parent test that expects that child to
// fail.
const buildWorldFatalEnv = "E2E_MODELEVAL_BUILD_WORLD_FATAL_CASE"

// buildWorldReturned is what a child prints when BuildWorld handed a broken
// world back instead of ending its test.
const buildWorldReturned = "BuildWorld returned a world that disagrees with its recipe"

// brokenBuilders are builders that disagree with what their recipe declares,
// one per promise BuildWorld holds a world to. The recipe asks for its one
// reserved name and declares neither a Verify nor an interactive world.
var brokenBuilders = map[string]builder{
	"facts": {build: func(*harness.Env) World {
		return World{Facts: map[string][]string{modelcorpus.FactProjectID: {"1"}}}
	}},
	"verify": {build: func(*harness.Env) World {
		return World{
			Facts:  map[string][]string{modelcorpus.FactServiceAccountUsername: {"svcacct"}},
			Verify: func(*harness.Env) error { return nil },
		}
	}},
	"interactive": {build: func(*harness.Env) World {
		return World{
			Facts:   map[string][]string{modelcorpus.FactServiceAccountUsername: {"svcacct"}},
			Respond: elicitationResponder("svcacct", nil),
		}
	}},
}

// TestBuildWorld_BrokenBuilder_RunsInAChildProcess builds a recipe with the
// broken builder a parent test named, and skips when none did, which is every
// ordinary run.
func TestBuildWorld_BrokenBuilder_RunsInAChildProcess(t *testing.T) {
	name := os.Getenv(buildWorldFatalEnv)
	if name == "" {
		t.Skip("runs only as the child of a test that expects it to fail")
	}
	broken, known := brokenBuilders[name]
	if !known {
		t.Fatalf("no broken builder is named %q", name)
	}
	builders[modelcorpus.RecipeServiceAccountName] = broken
	client, _ := commitRecorder(t, 1)
	BuildWorld(harness.NewDetached(t, client), modelcorpus.RecipeServiceAccountName)
	t.Error(buildWorldReturned)
}

// TestBuildWorld_BrokenBuilder_FailsTheTestNamingThePromise holds BuildWorld
// to each promise it checks a world against: the facts the corpus names, a
// Verify exactly when the recipe is declared verified, and a responder
// exactly when it is declared interactive. Each broken builder breaks one,
// and the failure ends the test that built it, so it runs in a child process,
// the coverage directory this process was given handed on.
func TestBuildWorld_BrokenBuilder_FailsTheTestNamingThePromise(t *testing.T) {
	cases := map[string]string{
		"facts":       "does not match what the corpus promises: produces nothing for " + modelcorpus.FactServiceAccountUsername,
		"verify":      "is declared verified=false and built a world with Verify=true",
		"interactive": "is declared interactive=false and built a world with Respond=true",
	}
	for name, want := range cases {
		t.Run(name, func(t *testing.T) {
			args := []string{"-test.run=^TestBuildWorld_BrokenBuilder_RunsInAChildProcess$", "-test.count=1"}
			for _, arg := range os.Args[1:] {
				if strings.HasPrefix(arg, "-test.gocoverdir=") {
					args = append(args, arg)
				}
			}
			// #nosec G204 G702 -- the binary is this test binary, and the
			// arguments are constants plus the coverage flag it was itself
			// started with.
			cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
			cmd.Env = append(os.Environ(), buildWorldFatalEnv+"="+name)
			out, err := cmd.CombinedOutput()
			if _, exited := errors.AsType[*exec.ExitError](err); !exited {
				t.Fatalf("the %q builder did not fail its child test (%v):\n%s", name, err, out)
			}
			if strings.Contains(string(out), buildWorldReturned) || !strings.Contains(string(out), want) {
				t.Errorf("the child printed:\n%s\nwant it to say %q", out, want)
			}
		})
	}
	if len(cases) != len(brokenBuilders) {
		t.Errorf("%d cases are checked of the %d broken builders a child can run", len(cases), len(brokenBuilders))
	}
}
