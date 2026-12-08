// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// modeleval_worlds_test.go drives every world the model evaluation builds
// against this package's stub GitLab, offline.
//
// A world is a handful of this package's builders composed by one entry of
// the model evaluation's three tables (test/e2e/modeleval/worlds.go), so the
// stub it is scripted against is this one, and the test lives in this
// directory's external test package because the model evaluation imports this
// package: a test of the package itself could not import it back. What
// export_test.go names is how it reaches the stub.
//
// Each case holds one recipe's world to what the evaluation reads of it:
// every fact the world produced, under the spelling the prompt renders and
// every other spelling the scorer accepts; the requests its builders sent, in
// order; the deletions its cleanup asked for of what the stub keeps in state;
// what its Verify says after the case did its work and after it did not; and,
// for an interactive world, what its responder answers with from the world.
// BuildWorld itself holds the facts to the keys the corpus promises, so a
// corpus that promises a key no builder makes fails here, without a GitLab.

package fixture_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/modelcorpus"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/modeleval"
)

// worldCase is one recipe's world as the stub answers it.
type worldCase struct {
	recipe modelcorpus.Recipe
	// runtime is what the probe would have said, for a world whose builders
	// need an administrator or a licensed tier.
	runtime harness.Runtime
	// settings is the run's configuration, for a world that reads a seed.
	settings map[string]string
	// script tells the stub what every request of the build is answered with.
	script func(*testing.T, *fixture.StubGitLab)
	// facts is every fact the world produces whose value the stub decides.
	facts map[string][]string
	// named are the facts whose value the builders make up from the run's
	// own scoping or a temporary directory, which the case holds to being
	// produced rather than to a value.
	named []string
	// sent is every request the scripted route was sent by the build, in
	// order, before any cleanup.
	sent []string
	// deletes is what the cleanup asks the stub to delete of the projects,
	// groups and users it keeps in state, in order.
	deletes []string
	// verdicts are successive answers to the read the world's Verify sends,
	// each with what Verify must say of it.
	verdicts []verdict
	// graphql is every GraphQL request the build and the verdicts sent, in
	// order, before any cleanup. The stub answers each from its queue
	// whatever the document asks and whatever it names, so this is what
	// holds a world to reading the object it made rather than another.
	graphql []graphqlRequest
	// respond is what the world's responder must answer, by property, when
	// a flow asks for those properties.
	respond map[string]string
}

// verdict is one reading of a Verify: the answer the stub gives the read,
// and what the verdict must mention, the empty string meaning the case did
// its work and Verify says nothing.
type verdict struct {
	script  func(*fixture.StubGitLab)
	wantHas string
}

// graphqlRequest is one GraphQL request a case expects: text its document
// carries, the field it mutates or reads, and the variables it carries, each
// a value or a factOf naming the fact whose value it is. A variable the case
// does not name is not looked at.
type graphqlRequest struct {
	document  string
	variables map[string]any
}

// factOf names the fact whose first value a GraphQL variable carries, for a
// name the builder made up from the run's own scoping.
type factOf string

// TestBuildWorld_EveryRecipe_BuildsItsWorldAgainstTheStub builds each recipe's
// world against the stub and holds it to its facts, its requests, its
// deletions, its verdicts and its answers.
func TestBuildWorld_EveryRecipe_BuildsItsWorldAgainstTheStub(t *testing.T) {
	for _, tc := range worldCases() {
		t.Run(string(tc.recipe), func(t *testing.T) {
			fixture.ShortWaits(t)
			stub, e := fixture.NewStubEnv(t, tc.runtime, tc.settings)
			tc.script(t, stub)
			if tc.deletes != nil {
				stub.ExpectDeletes(tc.deletes...)
			}

			world, known := modeleval.BuildWorld(e, tc.recipe)

			if !known {
				t.Fatalf("BuildWorld(%q) reports no builder for the recipe", tc.recipe)
			}
			if got := stub.Sent(); !sentAsExpected(got, tc.sent) {
				t.Errorf("the world's builders sent %q, want %q", got, tc.sent)
			}
			assertFacts(t, world.Facts, tc.facts, tc.named)
			assertVerdicts(t, e, stub, world, tc.verdicts)
			assertGraphQL(t, stub.GraphQLSent(), tc.graphql, world.Facts)
			assertResponds(t, world, tc.respond)
		})
	}
}

// TestBuildWorld_EveryRecipe_HasAnOfflineCase is the gate that keeps the
// table above whole: a recipe the model evaluation can build and nothing here
// drives is a world whose next change is caught only by a GitLab.
func TestBuildWorld_EveryRecipe_HasAnOfflineCase(t *testing.T) {
	driven := map[modelcorpus.Recipe]int{}
	for _, tc := range worldCases() {
		driven[tc.recipe]++
	}
	for _, recipe := range modeleval.Recipes() {
		t.Run(string(recipe), func(t *testing.T) {
			if driven[recipe] != 1 {
				t.Errorf("recipe %q is driven by %d offline cases, want exactly one", recipe, driven[recipe])
			}
		})
	}
}

// TestBuildWorld_UnknownRecipe_ReportsItWithoutBuilding covers the one
// answer BuildWorld gives without a builder: the recipe is not one it knows,
// and nothing was asked of GitLab.
func TestBuildWorld_UnknownRecipe_ReportsItWithoutBuilding(t *testing.T) {
	stub, e := fixture.NewStubEnv(t, harness.Runtime{}, nil)

	world, known := modeleval.BuildWorld(e, "no-such-recipe")

	if known || world.Facts != nil || world.Verify != nil || world.Respond != nil {
		t.Errorf("BuildWorld(no-such-recipe) = %+v, %t, want no world and false", world, known)
	}
	if sent := stub.Sent(); len(sent) != 0 {
		t.Errorf("BuildWorld(no-such-recipe) sent %q, want nothing", sent)
	}
}

// worldFatalEnv names the refusal [TestBuildWorld_FatalCase_NamedByTheParent_RunsInAChildProcess]
// builds a world into, and is set only by a parent test that expects that
// child to fail.
const worldFatalEnv = "E2E_MODELEVAL_WORLD_FATAL_CASE"

// worldFatalReturned is what a child prints when the world it built came back
// instead of ending its test, the one outcome a parent tells apart from the
// failure it expects.
const worldFatalReturned = "the world was built instead of failing its test"

// worldFatalCase is a world GitLab refuses part of: the recipe and how the
// stub is scripted for the refusal, and what the failure has to say.
type worldFatalCase struct {
	recipe modelcorpus.Recipe
	script func(*testing.T, *fixture.StubGitLab)
	want   []string
}

// TestBuildWorld_FatalCase_NamedByTheParent_RunsInAChildProcess builds the
// world a parent test named into its refusal, and skips when none did, which
// is every ordinary run.
func TestBuildWorld_FatalCase_NamedByTheParent_RunsInAChildProcess(t *testing.T) {
	name := os.Getenv(worldFatalEnv)
	if name == "" {
		t.Skip("runs only as the child of a test that expects it to fail")
	}
	tc, known := worldFatalCases()[name]
	if !known {
		t.Fatalf("no fatal world case is named %q", name)
	}
	fixture.ShortWaits(t)
	stub, e := fixture.NewStubEnv(t, harness.Runtime{}, nil)
	tc.script(t, stub)
	modeleval.BuildWorld(e, tc.recipe)
	t.Error(worldFatalReturned)
}

// TestBuildWorld_RefusedRead_FailsTheTestNamingTheRead runs each fatal world
// case in a child process and holds the child's failure to what it names.
//
// A world that cannot read what its facts are made of calls t.Fatalf, which
// ends the test that built it, so the branch can be watched only from outside
// the process it ends. The child is this test binary asked for the one test
// above, and the coverage directory this process was given is handed on, so
// what the child executes is counted in the profile of the run that started
// it.
func TestBuildWorld_RefusedRead_FailsTheTestNamingTheRead(t *testing.T) {
	for name, tc := range worldFatalCases() {
		t.Run(name, func(t *testing.T) {
			args := []string{"-test.run=^TestBuildWorld_FatalCase_NamedByTheParent_RunsInAChildProcess$", "-test.count=1"}
			for _, arg := range os.Args[1:] {
				if strings.HasPrefix(arg, "-test.gocoverdir=") {
					args = append(args, arg)
				}
			}
			// #nosec G204 G702 -- the binary is this test binary, and the
			// arguments are constants plus the coverage flag it was itself
			// started with.
			cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
			cmd.Env = append(os.Environ(), worldFatalEnv+"="+name)
			out, err := cmd.CombinedOutput()
			if _, exited := errors.AsType[*exec.ExitError](err); !exited {
				t.Fatalf("the %q case did not fail its child test (%v):\n%s", name, err, out)
			}
			if strings.Contains(string(out), worldFatalReturned) {
				t.Fatalf("in the %q case %s:\n%s", name, worldFatalReturned, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(string(out), want) {
					t.Errorf("the child printed:\n%s\nwant it to say %q", out, want)
				}
			}
		})
	}
}

// worldFatalCases are the refusals a world ends its test on that none of the
// fixture builders it is made of already ends it on: the head commit of the
// external status check world's merge request, read back by the world itself.
func worldFatalCases() map[string]worldFatalCase {
	statusCheckWorld := func(s *fixture.StubGitLab) {
		scriptMergeRequestWorld(s)
		s.Answers(http.MethodPost, projectPath(9, "/external_status_checks"), fixture.StubCreated(map[string]any{"id": 21}))
		s.Answers(http.MethodDelete, projectPath(9, "/external_status_checks/21"), fixture.StubNoContent())
	}
	return map[string]worldFatalCase{
		// The merge request has no status left to answer with, which is a
		// merge request gone by the time the world reads its head.
		"head read refused": {
			recipe: modelcorpus.RecipeExternalStatusCheck,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				statusCheckWorld(s)
				s.SetMergeStatuses()
			},
			want: []string{"reading merge request !3 of project 9 for its head commit: ", "404"},
		},
		"no head commit": {
			recipe: modelcorpus.RecipeExternalStatusCheck,
			script: func(_ *testing.T, s *fixture.StubGitLab) {
				statusCheckWorld(s)
				s.SetState(projectPath(9, "/merge_requests/3"), map[string]any{"iid": 3, "detailed_merge_status": "mergeable"})
			},
			want: []string{"merge request !3 of project 9 has no head commit"},
		},
	}
}

// sentAsExpected compares the requests a build sent with the ones a case
// expects, in order. An expected request ending in an asterisk matches every
// request it is a prefix of, for a path that carries a name the builder made
// up from the run's own scoping.
func sentAsExpected(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		prefix, wildcard := strings.CutSuffix(want[i], "*")
		if wildcard && strings.HasPrefix(got[i], prefix) {
			continue
		}
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// assertFacts holds a world's facts to the values the stub decided and to
// the keys whose values the builders named.
func assertFacts(t *testing.T, got, want map[string][]string, named []string) {
	t.Helper()
	for _, key := range slices.Sorted(maps.Keys(got)) {
		if slices.Contains(named, key) {
			if len(got[key]) == 0 || got[key][0] == "" {
				t.Errorf("fact %s = %q, want the name the builder made", key, got[key])
			}
			continue
		}
		expected, stubbed := want[key]
		if !stubbed {
			t.Errorf("fact %s = %q, which the case does not expect", key, got[key])
			continue
		}
		if !slices.Equal(got[key], expected) {
			t.Errorf("fact %s = %q, want %q", key, got[key], expected)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if _, produced := got[key]; !produced {
			t.Errorf("fact %s is missing, want %q", key, want[key])
		}
	}
	for _, key := range named {
		if _, produced := got[key]; !produced {
			t.Errorf("fact %s is missing, want the name the builder made", key)
		}
	}
}

// assertVerdicts reads a world's Verify once per verdict, the stub answering
// each reading as the verdict scripts it.
func assertVerdicts(t *testing.T, e *harness.Env, stub *fixture.StubGitLab, world modeleval.World, verdicts []verdict) {
	t.Helper()
	if (world.Verify != nil) != (len(verdicts) > 0) {
		t.Fatalf("the world has Verify=%t and the case holds it to %d verdicts", world.Verify != nil, len(verdicts))
	}
	for i, v := range verdicts {
		v.script(stub)
		err := world.Verify(e)
		switch {
		case v.wantHas == "" && err != nil:
			t.Errorf("verdict %d: Verify() = %v, want nothing to report", i, err)
		case v.wantHas != "" && err == nil:
			t.Errorf("verdict %d: Verify() reported nothing, want it to mention %q", i, v.wantHas)
		case v.wantHas != "" && !strings.Contains(err.Error(), v.wantHas):
			t.Errorf("verdict %d: Verify() = %v, want it to mention %q", i, err, v.wantHas)
		}
	}
}

// assertGraphQL holds the GraphQL requests a world sent to the ones its case
// expects, in order: the document by the text it must carry, and each
// variable the case names as variableMismatch reads it. A case that expects
// none holds its world to sending none.
func assertGraphQL(t *testing.T, got []fixture.StubGraphQL, want []graphqlRequest, facts map[string][]string) {
	t.Helper()
	if len(got) != len(want) {
		documents := make([]string, len(got))
		for i, sent := range got {
			documents[i] = sent.Document
		}
		t.Errorf("the world sent %d GraphQL requests, want %d: %q", len(got), len(want), documents)
		return
	}
	for i, expected := range want {
		if !strings.Contains(got[i].Document, expected.document) {
			t.Errorf("GraphQL request %d sent %q, want a document carrying %q", i, got[i].Document, expected.document)
		}
		for _, name := range slices.Sorted(maps.Keys(expected.variables)) {
			sent := got[i].Variables[name]
			if mismatch := variableMismatch(sent, expected.variables[name], facts); mismatch != "" {
				encoded, err := json.Marshal(sent)
				if err != nil {
					t.Fatalf("encoding the variable %s the world sent: %v", name, err)
				}
				t.Errorf("GraphQL request %d carried %s = %s: %s", i, name, encoded, mismatch)
			}
		}
	}
}

// variableMismatch says how a variable the stub decoded differs from what a
// case expects of it, and is empty when it does not. An expected object is
// held only to the members it names, so an input object is checked by the
// names it must carry and not by everything else the builder put in it; a
// factOf is the fact's first value; any other value is compared as JSON.
func variableMismatch(got, want any, facts map[string][]string) string {
	switch want := want.(type) {
	case map[string]any:
		object, isObject := got.(map[string]any)
		if !isObject {
			return "want an object"
		}
		for _, member := range slices.Sorted(maps.Keys(want)) {
			if mismatch := variableMismatch(object[member], want[member], facts); mismatch != "" {
				return member + ": " + mismatch
			}
		}
		return ""
	case factOf:
		if len(facts[string(want)]) == 0 {
			return "the case names fact " + string(want) + ", which the world did not produce"
		}
		return variableMismatch(got, facts[string(want)][0], facts)
	}
	wantJSON, wantErr := json.Marshal(want)
	gotJSON, gotErr := json.Marshal(got)
	if wantErr != nil || gotErr != nil {
		return "cannot be encoded: " + errors.Join(wantErr, gotErr).Error()
	}
	if string(gotJSON) != string(wantJSON) {
		return "want " + string(wantJSON)
	}
	return ""
}

// assertResponds asks an interactive world's responder for the properties the
// case names and holds each answer to the world's own value.
func assertResponds(t *testing.T, world modeleval.World, want map[string]string) {
	t.Helper()
	if (world.Respond != nil) != (want != nil) {
		t.Fatalf("the world has Respond=%t and the case expects answers %v", world.Respond != nil, want)
	}
	if want == nil {
		return
	}
	properties := map[string]any{}
	for key := range want {
		properties[key] = map[string]any{"type": "string"}
	}
	result, err := world.Respond(context.Background(), &mcp.ElicitRequest{Params: &mcp.ElicitParams{
		RequestedSchema: map[string]any{"type": "object", "properties": properties},
	}})
	if err != nil {
		t.Fatalf("Respond() error = %v", err)
	}
	if result.Action != "accept" {
		t.Errorf("Respond() answered %q, want accept", result.Action)
	}
	for key, value := range want {
		if result.Content[key] != value {
			t.Errorf("Respond() answered %s = %v, want %q from the world", key, result.Content[key], value)
		}
	}
}

// The answers a Verify reads.

// answering scripts what one read is answered with, for a verdict.
func answering(method, path string, answer fixture.StubAnswer) func(*fixture.StubGitLab) {
	return func(s *fixture.StubGitLab) { s.Answers(method, path, answer) }
}

// answeringUnder scripts what every read under a prefix is answered with,
// for a read whose path carries a name the builder made up.
func answeringUnder(method, prefix string, answer fixture.StubAnswer) func(*fixture.StubGitLab) {
	return func(s *fixture.StubGitLab) { s.AnswersUnder(method, prefix, answer) }
}

// goneThenThere is the set of verdicts every Verify that reads one object
// back is held to: the object gone is the case having done its work, the
// object there is the case not having done it, which Verify names, and a read
// GitLab refused is a world that came apart, which Verify reports with the
// refusal.
func goneThenThere(path string, body any, stillThere string) []verdict {
	return []verdict{
		{script: answering(http.MethodGet, path, fixture.StubRefusal(http.StatusNotFound, "404 Not Found"))},
		{script: answering(http.MethodGet, path, fixture.StubOK(body)), wantHas: stillThere},
		{script: answering(http.MethodGet, path, fixture.StubRefusal(http.StatusForbidden, "403 Forbidden")), wantHas: "403 Forbidden"},
	}
}

// The objects the stub keeps in state, and what a world reads of them.

// number spells an identifier the way the facts do.
func number(id int64) string { return strconv.FormatInt(id, 10) }

// stubProjectPath is the path the stub gives project id.
func stubProjectPath(id int64) string { return "eval/p" + number(id) }

// stubRemoteURL is the clone address the stub gives project id.
func stubRemoteURL(id int64) string { return "http://stub.example/" + stubProjectPath(id) + ".git" }

// scriptProjects tells the stub to create the given projects, in order, and
// keeps each in state so its deletion is answered.
func scriptProjects(s *fixture.StubGitLab, ids ...int64) {
	answers := make([]fixture.StubAnswer, 0, len(ids))
	for _, id := range ids {
		s.AddProject(id, "p"+number(id), stubProjectPath(id))
		answers = append(answers, fixture.StubCreated(map[string]any{
			"id": id, "name": "p" + number(id), "path_with_namespace": stubProjectPath(id),
			"default_branch": "main", "http_url_to_repo": stubRemoteURL(id),
		}))
	}
	s.Answers(http.MethodPost, "/api/v4/projects", answers...)
}

// scriptGroups is the same for groups.
func scriptGroups(s *fixture.StubGitLab, ids ...int64) {
	answers := make([]fixture.StubAnswer, 0, len(ids))
	for _, id := range ids {
		s.AddGroup(id, "g"+number(id), stubGroupPath(id))
		answers = append(answers, fixture.StubCreated(map[string]any{
			"id": id, "name": "g" + number(id), "full_path": stubGroupPath(id),
		}))
	}
	s.Answers(http.MethodPost, "/api/v4/groups", answers...)
}

// stubGroupPath is the path the stub gives group id.
func stubGroupPath(id int64) string { return "eval-g" + number(id) }

// projectFacts are the facts a world built on project id carries.
func projectFacts(id int64) map[string][]string {
	return map[string][]string{
		modelcorpus.FactProjectPath:   {stubProjectPath(id), number(id)},
		modelcorpus.FactProjectID:     {number(id), stubProjectPath(id)},
		modelcorpus.FactDefaultBranch: {"main"},
		modelcorpus.FactRemoteURL:     {stubRemoteURL(id)},
	}
}

// groupFacts are the facts a world built on group id carries.
func groupFacts(id int64) map[string][]string {
	return map[string][]string{
		modelcorpus.FactGroupPath: {stubGroupPath(id), number(id)},
		modelcorpus.FactGroupID:   {number(id), stubGroupPath(id)},
	}
}

// projectDeletes is what the deletion of project id asks the stub for: the
// mark, then the permanent removal under the path the mark renamed it to.
func projectDeletes(id int64) []string {
	return objectDeletes("project", id, "eval%2Fp")
}

// groupDeletes is the same for group id.
func groupDeletes(id int64) []string {
	return objectDeletes("group", id, "eval-g")
}

// objectDeletes is the two-step deletion of one project or group.
func objectDeletes(kind string, id int64, escapedPrefix string) []string {
	return []string{
		kind + " " + number(id) + " ",
		kind + " " + number(id) + " full_path=" + escapedPrefix + number(id) + "-deletion_scheduled-" + number(id) + "&permanently_remove=true",
	}
}

// with merges fact maps, a later one winning, the way the worlds compose
// theirs.
func with(parts ...map[string][]string) map[string][]string {
	merged := map[string][]string{}
	for _, part := range parts {
		maps.Copy(merged, part)
	}
	return merged
}

// concat joins lists of requests or deletions, for a case that reads as the
// builders it runs.
func concat(parts ...[]string) []string {
	var joined []string
	for _, part := range parts {
		joined = append(joined, part...)
	}
	return joined
}

// admin is the probe's answer for an administrator's token.
var admin = harness.Runtime{Admin: true, Username: "root", UserID: 1}

// The requests the builders every world shares send.
const (
	createProject = "POST /api/v4/projects"
	createGroup   = "POST /api/v4/groups"
)

// projectPath is the API path of project id with a suffix.
func projectPath(id int64, suffix string) string {
	return "/api/v4/projects/" + number(id) + suffix
}

// groupPathOf is the API path of group id with a suffix.
func groupPathOf(id int64, suffix string) string {
	return "/api/v4/groups/" + number(id) + suffix
}

// worldCases is every recipe's case, in the order the model evaluation
// declares its three tables.
func worldCases() []worldCase {
	return slices.Concat(freeWorldCases(), destructiveWorldCases(), licensedWorldCases())
}
