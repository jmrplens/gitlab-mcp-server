// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// stub_test.go is the GitLab the fixture tests run against: an httptest
// server answering the handful of endpoints the builders' pure halves call,
// with the delayed-deletion dance and the eventual-consistency answers a real
// one gives. It exists so the two-step delete, the waits and the sweep can be
// driven without a GitLab, on every push.
//
// Beside it are the two ways a test reaches a whole builder rather than the
// half that takes a client: an Env pointed at the stub, and a child test
// process for the branch where a builder fails the test that called it.

package fixture

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/netfixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// stubToken is the credential the stub client sends; the stub never checks
// it.
const stubToken = "glpat-fixture-stub"

// deletionSuffix is what GitLab appends to the path of an object it has
// marked for deletion.
const deletionSuffix = "-deletion_scheduled-"

// stubObject is a project or a group as the stub keeps it.
type stubObject struct {
	ID     int64
	Name   string
	Path   string
	Marked bool
	// permanentRemoveUnsupported makes the object refuse a permanent-remove
	// with the message GitLab returns for a top-level group on an instance
	// with delayed deletion, which can only be marked, never purged, through
	// the API.
	permanentRemoveUnsupported bool
	// permanentRemoveStatus is the status that refusal carries; zero means
	// the 400 GitLab answers with, and a test sets another to prove the
	// tolerance reads the status and not only the words.
	permanentRemoveStatus int
	// transferMarkRefusals is how many plain DELETEs are refused the way
	// GitLab 19.4 refuses to mark an object whose transfer is under way,
	// before the mark is accepted; transferMarkStatus is the status they
	// carry, zero meaning GitLab's 400.
	transferMarkRefusals int
	transferMarkStatus   int
	// transferLandsAfterMark is a transfer that completes between the mark
	// and the permanent removal: the first permanent DELETE finds the object
	// moved to transferredPath and no longer marked, and is refused for it.
	transferLandsAfterMark bool
	transferredPath        string
	// fields are added to what a read or an edit of a project answers, for a
	// test of a builder that reads a setting back off the project.
	fields map[string]any
}

// stubGitLab is the in-memory instance one test drives.
type stubGitLab struct {
	t *testing.T

	mu       sync.Mutex
	projects map[int64]*stubObject
	groups   map[int64]*stubObject
	users    map[int64]string
	// snippets is what the snippet listing answers. It holds nothing unless
	// a test adds to it, so every test that never thinks about snippets
	// still sees a sweep that finds none.
	snippets map[int64]stubSnippet
	// deletes records every DELETE the stub answered, as "kind id params".
	deletes []string
	// wantDeletes, when set by expectDeletes, is what deletes must hold once
	// the cleanups have run: the deletion a builder registered for an object
	// the stub keeps in state (a project, a group, a user), which no script
	// answers and requireScriptsAsked would otherwise not see.
	wantDeletes []string
	// listings records every listing the stub answered, which is how a test
	// sees what a sweep searched by.
	listings []stubRequest
	// refusals is the status a request path is refused with, for a test of
	// what a sweep does when it cannot read a kind at all or cannot delete
	// one object of it. The listings and a user's deletion answer it.
	refusals map[string]int
	// branchMisses is how many branch reads answer 404 before the branch
	// appears, which is how a stub says "not yet".
	branchMisses int
	// branchAppearsAfterCommit makes a commit to a project's commits endpoint
	// clear branchMisses, the way a commit to an empty repository creates the
	// branch on a real GitLab. A test of the default-branch recovery sets it
	// so the branch its wait never saw from the README job appears once the
	// recovery has committed.
	branchAppearsAfterCommit bool
	// branchReads records the method of every branch read, since GitLab
	// answers a HEAD and a GET of a branch from different sources.
	branchReads []string
	// branchSlowReads is how many branch reads block for branchReadDelay
	// before answering, decremented per slow read. It stands in for a read
	// still in flight when a wait's budget runs out: the poll context cancels
	// the request mid-flight, so the read returns that context's error rather
	// than letting the poll's own timer fire.
	branchSlowReads int
	branchReadDelay time.Duration
	// mergeStatuses and pipelineStatuses are answered one per read, the
	// last repeating.
	mergeStatuses    []string
	pipelineStatuses []string
	// pipelineFailures is how many pipeline reads answer 502 first.
	pipelineFailures int
	// pipelineGoneAfter, when positive, is how many pipeline reads are
	// answered before every later one is answered 404, as a pipeline deleted
	// between two reads of it would be; pipelineReads counts them.
	pipelineGoneAfter int
	pipelineReads     int
	// enqueued is what the Sidekiq stats report, decremented per read.
	enqueued int64
	// sidekiqRefused makes the stats answer 403, as they do for a token
	// that is not an administrator's.
	sidekiqRefused bool
	// runners is what the runner listing answers.
	runners []*gl.Runner
	// state is what the World's readers see, keyed by the request path.
	state map[string]any
	// graphqlAnswers are answered one per document, the last repeating,
	// each the raw body of a GraphQL response.
	graphqlAnswers []string
	// graphqlLastAnswered is the element of graphqlAnswers that answered once
	// it was the only one left, the one that repeats. requireScriptsAsked
	// reads it to tell a last answer that answered from one nothing asked
	// for; it is the element's address rather than a flag so a test that
	// queues new answers is not taken to have been asked for them.
	graphqlLastAnswered *string
	// graphqlDocuments records every document the stub was sent, and
	// graphqlVariables the variables each carried, in the same order.
	graphqlDocuments []string
	graphqlVariables []map[string]any
	// hookEventAnswers are the raw bodies of the hook events listing,
	// answered one per read, the last repeating; a body that is not JSON is
	// answered as a 404, which is how a real GitLab answers before the
	// first delivery on some releases.
	hookEventAnswers []string
	// scripted holds the answers the catch-all route gives, keyed by method
	// and path, consumed one per request with the last one repeating.
	scripted map[string][]scriptedAnswer
	// scriptedUnder holds answers for every path under a prefix, keyed by
	// method and prefix, for a request whose path carries a name the builder
	// made up (a variable key, a tag, an alias) and a test cannot spell ahead.
	// An exact script wins over one of these.
	scriptedUnder map[string][]scriptedAnswer
	// askedExact and askedUnder record which keys of scripted and of
	// scriptedUnder answered at least one request, so a script nothing asked
	// for fails its test once the cleanups have run.
	askedExact map[string]bool
	askedUnder map[string]bool
	// requests records what the catch-all route was sent, in order.
	requests []stubRequest

	server *httptest.Server
}

// stubSnippet is a snippet the listing answers with. A zero ProjectID is a
// personal snippet, which GitLab answers with a null project_id.
type stubSnippet struct {
	Title     string
	ProjectID int64
}

// scriptedAnswer is one answer the stub was told to give.
type scriptedAnswer struct {
	status int
	body   any
}

// stubRequest is a request the catch-all route answered, as a test reads it
// back: enough to assert what a builder put on the wire without asserting the
// exact bytes client-go chose to encode it as.
type stubRequest struct {
	Method string
	Path   string
	Query  url.Values
	Body   map[string]any
}

// newStubGitLab starts a stub and returns it beside a client pointed at it.
func newStubGitLab(t *testing.T) (*stubGitLab, *gitlabclient.Client) {
	t.Helper()

	stub := &stubGitLab{
		t:             t,
		projects:      map[int64]*stubObject{},
		groups:        map[int64]*stubObject{},
		users:         map[int64]string{},
		snippets:      map[int64]stubSnippet{},
		state:         map[string]any{},
		scripted:      map[string][]scriptedAnswer{},
		scriptedUnder: map[string][]scriptedAnswer{},
		askedExact:    map[string]bool{},
		askedUnder:    map[string]bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v4/projects", stub.listProjects)
	mux.HandleFunc("/api/v4/projects/{id}", stub.project)
	mux.HandleFunc("/api/v4/groups", stub.listGroups)
	mux.HandleFunc("/api/v4/groups/{id}", stub.group)
	mux.HandleFunc("/api/v4/users", stub.listUsers)
	mux.HandleFunc("/api/v4/users/{id}", stub.user)
	// A snippet's deletion is left to the script, under the catch-all
	// below: a sweep that deletes a snippet nothing scripted fails its test,
	// which is the strictness a sweep's test wants.
	mux.HandleFunc("/api/v4/snippets", stub.listSnippets)
	mux.HandleFunc("/api/v4/sidekiq/job_stats", stub.sidekiq)
	mux.HandleFunc("/api/v4/runners/all", stub.listRunners)
	mux.HandleFunc("/api/v4/projects/{id}/repository/branches/{branch...}", stub.branch)
	// Named on its own, because the branch pattern above ends in a wildcard
	// and ServeMux answers the bare collection path with a redirect to it,
	// which client-go follows as a read: a branch creation would come back
	// as a branch with no name rather than reaching the script.
	mux.HandleFunc("/api/v4/projects/{id}/repository/branches", stub.scriptedRoute)
	mux.HandleFunc("/api/v4/projects/{id}/merge_requests/{iid}", stub.mergeRequest)
	mux.HandleFunc("/api/v4/projects/{id}/pipelines/{pipeline}", stub.pipeline)
	mux.HandleFunc("/api/v4/projects/{id}/issues/{iid}", stub.stateAnswer)
	mux.HandleFunc("/api/v4/projects/{id}/labels/{label}", stub.stateAnswer)
	mux.HandleFunc("/api/v4/projects/{id}/milestones/{milestone}", stub.stateAnswer)
	mux.HandleFunc("/api/v4/groups/{id}/hooks/{hook}/events", stub.hookEvents)
	mux.HandleFunc("/api/graphql", stub.graphql)
	// Everything else under the API root is answered from the script. The
	// routes above are more specific patterns, so ServeMux still prefers
	// them; this one is what the recipe tests add an endpoint through, and
	// it keeps the catch-all's rule that an unasked-for request is a bug by
	// failing the test when nothing is scripted for it.
	mux.HandleFunc("/api/v4/", stub.scriptedRoute)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("stub GitLab: unexpected %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	})
	stub.server = httptest.NewServer(mux)
	t.Cleanup(stub.server.Close)
	// Registered after the server's close and before any Env the test builds
	// on the stub, so it runs after that Env's ledger (cleanups run last in,
	// first out) and before the server goes away: a deletion a builder
	// registered has been sent by then, and a script for it that nothing asked
	// for means the builder stopped registering it.
	t.Cleanup(stub.requireScriptsAsked)

	client, err := gitlabclient.NewClientWithTokenRetries(stub.server.URL, stubToken, false, true)
	if err != nil {
		t.Fatalf("building a client for the stub: %v", err)
	}
	return stub, client
}

// configure changes the stub's answers under its lock, so a test's setup
// and the handlers that read it are ordered the way the race detector can
// see.
func (s *stubGitLab) configure(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

// addProject registers a project with the stub.
func (s *stubGitLab) addProject(id int64, name, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[id] = &stubObject{ID: id, Name: name, Path: path}
}

// addGroup registers a group with the stub.
func (s *stubGitLab) addGroup(id int64, name, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups[id] = &stubObject{ID: id, Name: name, Path: path}
}

// addTopLevelGroup registers a group whose permanent removal GitLab refuses,
// as it does for a top-level group on an instance with delayed deletion.
func (s *stubGitLab) addTopLevelGroup(id int64, name, path string) {
	s.addTopLevelGroupRefusing(id, name, path, http.StatusBadRequest)
}

// addTopLevelGroupRefusing is addTopLevelGroup with the refusal carried under
// the given status rather than GitLab's 400.
func (s *stubGitLab) addTopLevelGroupRefusing(id int64, name, path string, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups[id] = &stubObject{ID: id, Name: name, Path: path, permanentRemoveUnsupported: true, permanentRemoveStatus: status}
}

// addUser registers a user with the stub.
func (s *stubGitLab) addUser(id int64, username string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[id] = username
}

// addSnippet registers a snippet with the stub's listing: a personal one
// when projectID is zero, and otherwise one written in that project.
func (s *stubGitLab) addSnippet(id int64, title string, projectID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snippets[id] = stubSnippet{Title: title, ProjectID: projectID}
}

// expectDeletes says what the stub must have been asked to delete, in order,
// once the cleanups have run, for a builder that registers the deletion of an
// object the stub keeps in state. requireScriptsAsked checks it after the
// Env's ledger, which is where the deletion is sent; an assertion in the test
// body would run before it.
func (s *stubGitLab) expectDeletes(want ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wantDeletes = want
}

// recordedDeletes returns what the stub was asked to delete, in order.
func (s *stubGitLab) recordedDeletes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.deletes...)
}

// recordedListings returns the listings the stub answered, in order.
func (s *stubGitLab) recordedListings() []stubRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]stubRequest(nil), s.listings...)
}

// recordListing notes one listing the stub is answering, and reports true
// when a test asked for that listing to be refused, having answered the
// refusal itself; the caller holds the lock.
func (s *stubGitLab) recordListing(w http.ResponseWriter, r *http.Request) bool {
	s.listings = append(s.listings, stubRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query()})
	return s.refuse(w, r)
}

// refuse answers the refusal a test asked for on the request's path, and
// reports whether there was one; the caller holds the lock.
func (s *stubGitLab) refuse(w http.ResponseWriter, r *http.Request) bool {
	status, refused := s.refusals[r.URL.Path]
	if refused {
		writeError(w, status, strconv.Itoa(status)+" refused by the stub")
	}
	return refused
}

// remaining returns the paths of the projects and groups still there.
func (s *stubGitLab) remaining() (projects, groups []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		projects = append(projects, p.Path)
	}
	for _, g := range s.groups {
		groups = append(groups, g.Path)
	}
	return projects, groups
}

// writeJSON answers with a JSON body. A body that does not encode is a bug in
// the stub, answered as a 500 so the calling test sees it as an error.
func writeJSON(w http.ResponseWriter, status int, body any) {
	data, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "stub: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// writeError answers the way GitLab refuses something.
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"message": message})
}

// pathID reads a numeric path value.
func pathID(r *http.Request, name string) int64 {
	id, _ := strconv.ParseInt(r.PathValue(name), 10, 64)
	return id
}

// projectJSON is a project as the stub serializes it.
func projectJSON(p *stubObject) map[string]any {
	serialized := map[string]any{
		"id": p.ID, "name": p.Name, "path_with_namespace": p.Path, "path": lastSegment(p.Path),
		"default_branch": "main", "visibility": "private", "description": "", "archived": false,
	}
	maps.Copy(serialized, p.fields)
	return serialized
}

// addProjectWith registers a project whose reads and edits answer the given
// fields beside the stub's own.
func (s *stubGitLab) addProjectWith(id int64, name, path string, fields map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.projects[id] = &stubObject{ID: id, Name: name, Path: path, fields: fields}
}

// groupJSON is a group as the stub serializes it.
func groupJSON(g *stubObject) map[string]any {
	return map[string]any{"id": g.ID, "name": g.Name, "full_path": g.Path, "path": lastSegment(g.Path), "visibility": "private"}
}

// listProjects answers the project listing, filtered by search, and a
// creation from the script, since what a created project is named is the
// test's to decide.
func (s *stubGitLab) listProjects(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.scriptedRoute(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordListing(w, r) {
		return
	}
	search := r.URL.Query().Get("search")
	var out []map[string]any
	for _, p := range s.projects {
		if strings.Contains(p.Name, search) || strings.Contains(p.Path, search) {
			out = append(out, projectJSON(p))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// listGroups answers the group listing, filtered by search, and a creation
// from the script, like the project listing.
func (s *stubGitLab) listGroups(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.scriptedRoute(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordListing(w, r) {
		return
	}
	search := r.URL.Query().Get("search")
	var out []map[string]any
	for _, g := range s.groups {
		if strings.Contains(g.Name, search) || strings.Contains(g.Path, search) {
			out = append(out, groupJSON(g))
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// listUsers answers the user listing, filtered by search, and a creation from
// the script, like the project listing.
func (s *stubGitLab) listUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.scriptedRoute(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordListing(w, r) {
		return
	}
	search := r.URL.Query().Get("search")
	var out []map[string]any
	for id, username := range s.users {
		if strings.Contains(username, search) {
			out = append(out, map[string]any{"id": id, "username": username, "name": username})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// listSnippets answers the snippet listing in ID order, with the null
// project_id GitLab gives a personal snippet, and a creation from the script,
// like the project listing.
//
// GitLab's snippet listing takes no search, so neither does this one: a
// sweep that searched it would be sending a parameter GitLab ignores, and the
// recorded query is what shows it did not.
func (s *stubGitLab) listSnippets(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.scriptedRoute(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recordListing(w, r) {
		return
	}
	out := []map[string]any{}
	for _, id := range slices.Sorted(maps.Keys(s.snippets)) {
		snippet := s.snippets[id]
		var projectID any
		if snippet.ProjectID != 0 {
			projectID = snippet.ProjectID
		}
		out = append(out, map[string]any{"id": id, "title": snippet.Title, "project_id": projectID})
	}
	writeJSON(w, http.StatusOK, out)
}

// user answers a user's deletion.
func (s *stubGitLab) user(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := pathID(r, "id")
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "stub: only DELETE is answered for users")
		return
	}
	if s.refuse(w, r) {
		return
	}
	if _, ok := s.users[id]; !ok {
		writeError(w, http.StatusNotFound, "404 User Not Found")
		return
	}
	delete(s.users, id)
	s.deletes = append(s.deletes, "user "+strconv.FormatInt(id, 10))
	w.WriteHeader(http.StatusNoContent)
}

// project answers reads and the two deletion steps for one project.
func (s *stubGitLab) project(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.object(w, r, "project", s.projects, projectJSON)
}

// group answers reads and the two deletion steps for one group.
func (s *stubGitLab) group(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.object(w, r, "group", s.groups, groupJSON)
}

// object is the delayed-deletion dance a real GitLab does: a plain DELETE
// marks and renames, a second plain DELETE is refused as already marked, and
// a permanent DELETE needs the renamed path.
func (s *stubGitLab) object(w http.ResponseWriter, r *http.Request, kind string, objects map[int64]*stubObject, serialize func(*stubObject) map[string]any) {
	id := pathID(r, "id")
	query := r.URL.Query()
	if r.Method == http.MethodDelete {
		s.deletes = append(s.deletes, fmt.Sprintf("%s %d %s", kind, id, query.Encode()))
	}
	obj, ok := objects[id]
	if !ok {
		writeError(w, http.StatusNotFound, "404 "+kind+" Not Found")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, serialize(obj))
		return
	}
	// An edit answers with the object, the way a real GitLab does. The
	// builders that edit one do it for the side effect rather than for the
	// answer, and an audit event is the side effect they are after.
	if r.Method == http.MethodPut {
		writeJSON(w, http.StatusOK, serialize(obj))
		return
	}
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "stub: unexpected method")
		return
	}
	if query.Get("permanently_remove") != "true" {
		if obj.transferMarkRefusals > 0 {
			obj.transferMarkRefusals--
			status := obj.transferMarkStatus
			if status == 0 {
				status = http.StatusBadRequest
			}
			writeError(w, status, `State cannot transition via "schedule deletion"`)
			return
		}
		if obj.Marked {
			writeError(w, http.StatusBadRequest, "Project has been already marked for deletion")
			return
		}
		obj.Marked = true
		obj.Path += deletionSuffix + strconv.FormatInt(id, 10)
		writeJSON(w, http.StatusAccepted, map[string]string{"message": "202 Accepted"})
		return
	}
	if obj.permanentRemoveUnsupported {
		status := obj.permanentRemoveStatus
		if status == 0 {
			status = http.StatusBadRequest
		}
		writeError(w, status, "`permanently_remove` option is only available for subgroups.")
		return
	}
	if obj.transferLandsAfterMark {
		obj.transferLandsAfterMark = false
		obj.Marked = false
		obj.Path = obj.transferredPath
	}
	if !obj.Marked {
		writeError(w, http.StatusBadRequest, kind+" must be marked for deletion first")
		return
	}
	if query.Get("full_path") != obj.Path {
		writeError(w, http.StatusBadRequest, "full_path is incorrect")
		return
	}
	delete(objects, id)
	writeJSON(w, http.StatusAccepted, map[string]string{"message": "202 Accepted"})
}

// sidekiq answers the job stats, with one fewer job enqueued per read.
func (s *stubGitLab) sidekiq(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sidekiqRefused {
		writeError(w, http.StatusForbidden, "403 Forbidden")
		return
	}
	enqueued := s.enqueued
	if s.enqueued > 0 {
		s.enqueued--
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": map[string]any{"processed": 1, "failed": 0, "enqueued": enqueued}})
}

// listRunners answers the instance runner listing, or the refusal a test
// asked for on it.
func (s *stubGitLab) listRunners(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := r.URL.Query().Get("type"); got != "instance_type" {
		s.t.Errorf("runner listing asked for type %q, want instance_type", got)
	}
	if s.refuse(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, s.runners)
}

// branch answers the refusal a test asked for on the branch's path, or 404
// until the configured misses are spent, then the branch.
//
// A read a test marked slow blocks for branchReadDelay first, outside the
// lock, so the request's own context (the poll's, cancelled when the wait's
// budget ends) can end it: a budget that expires while this read is in flight
// is exactly what [TestEnsureDefaultBranch_SlowReadInFlightAtDeadline_Recovers]
// drives.
func (s *stubGitLab) branch(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.branchReads = append(s.branchReads, r.Method)
	delay := time.Duration(0)
	if s.branchSlowReads > 0 {
		s.branchSlowReads--
		delay = s.branchReadDelay
	}
	s.mu.Unlock()
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-r.Context().Done():
			return
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse(w, r) {
		return
	}
	name, _ := url.PathUnescape(r.PathValue("branch"))
	if s.branchMisses > 0 {
		s.branchMisses--
		writeError(w, http.StatusNotFound, "404 Branch Not Found")
		return
	}
	if answer, ok := s.state[r.URL.Path]; ok {
		writeJSON(w, http.StatusOK, answer)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"name": name, "protected": false, "commit": map[string]any{"id": "abc123"}})
}

// mergeRequest answers the next merge status, the last repeating, and an
// update from the script, since what GitLab kept of it is the test's to say.
func (s *stubGitLab) mergeRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		s.scriptedRoute(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if answer, ok := s.state[r.URL.Path]; ok {
		writeJSON(w, http.StatusOK, answer)
		return
	}
	status := nextStatus(&s.mergeStatuses)
	if status == "" {
		writeError(w, http.StatusNotFound, "404 Not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"iid": pathID(r, "iid"), "detailed_merge_status": status})
}

// pipeline answers the configured failures, then the next status, or the
// whole pipeline a test put under the request path when it needs more of one
// than its status.
func (s *stubGitLab) pipeline(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pipelineFailures > 0 {
		s.pipelineFailures--
		writeError(w, http.StatusBadGateway, "502 Bad Gateway")
		return
	}
	if s.pipelineGoneAfter > 0 {
		s.pipelineReads++
		if s.pipelineReads > s.pipelineGoneAfter {
			writeError(w, http.StatusNotFound, "404 Pipeline Not Found")
			return
		}
	}
	if answer, ok := s.state[r.URL.Path]; ok {
		writeJSON(w, http.StatusOK, answer)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": pathID(r, "pipeline"), "status": nextStatus(&s.pipelineStatuses)})
}

// stateAnswer answers the refusal a test asked for on the request path,
// otherwise whatever the test put under it, and an update from the script,
// like a merge request.
func (s *stubGitLab) stateAnswer(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		s.scriptedRoute(w, r)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refuse(w, r) {
		return
	}
	if answer, ok := s.state[r.URL.Path]; ok {
		writeJSON(w, http.StatusOK, answer)
		return
	}
	writeError(w, http.StatusNotFound, "404 Not Found")
}

// graphql answers the next scripted body to any document, recording the
// document it was sent.
func (s *stubGitLab) graphql(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()

	var document struct {
		Query     string         `json:"query"`
		Variables map[string]any `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&document); err != nil {
		writeError(w, http.StatusBadRequest, "malformed document: "+err.Error())
		return
	}
	s.graphqlDocuments = append(s.graphqlDocuments, document.Query)
	s.graphqlVariables = append(s.graphqlVariables, document.Variables)
	if len(s.graphqlAnswers) == 1 {
		s.graphqlLastAnswered = &s.graphqlAnswers[0]
	}
	body := nextStatus(&s.graphqlAnswers)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// hookEvents answers the next scripted hook events body, or a 404 for a
// body that is not JSON.
func (s *stubGitLab) hookEvents(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	body := nextStatus(&s.hookEventAnswers)
	if !json.Valid([]byte(body)) {
		writeError(w, http.StatusNotFound, "404 Not Found")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

// answers tells the stub what to answer one method and path with, in order,
// the last answer repeating.
func (s *stubGitLab) answers(method, path string, answers ...scriptedAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scripted[method+" "+path] = answers
}

// answersUnder tells the stub what to answer one method with on every path
// under prefix, in order, the last answer repeating.
func (s *stubGitLab) answersUnder(method, prefix string, answers ...scriptedAnswer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scriptedUnder[method+" "+prefix] = answers
}

// unscript drops what a shared script helper told the stub to answer one
// method and path with, for a test that expects the request never to be sent:
// sending it then fails the test, and an answer nothing asked for does not.
func (s *stubGitLab) unscript(method, path string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := method + " " + path
	if _, known := s.scripted[key]; !known {
		s.t.Errorf("stub GitLab: unscripting %s, which nothing scripted", key)
	}
	delete(s.scripted, key)
}

// scriptFor returns the answers scripted for one request key and the key they
// are held under: the exact script when there is one, and otherwise the one
// under the longest prefix of the path. The caller holds the lock.
func (s *stubGitLab) scriptFor(key string) ([]scriptedAnswer, string) {
	if scripted, known := s.scripted[key]; known {
		return scripted, key
	}
	var held string
	for prefix := range s.scriptedUnder {
		if strings.HasPrefix(key, prefix) && len(prefix) > len(held) {
			held = prefix
		}
	}
	return s.scriptedUnder[held], held
}

// consume pops the next answer of the script held under key, keeping the
// last one. The caller holds the lock.
func (s *stubGitLab) consume(key string, scripted []scriptedAnswer) scriptedAnswer {
	answer := scripted[0]
	_, exact := s.scripted[key]
	if exact {
		s.askedExact[key] = true
	} else {
		s.askedUnder[key] = true
	}
	if len(scripted) > 1 {
		if exact {
			s.scripted[key] = scripted[1:]
		} else {
			s.scriptedUnder[key] = scripted[1:]
		}
	}
	return answer
}

// requireScriptsAsked fails the test for every script nothing asked for: a
// REST script, a GraphQL answer still queued, and a deletion expectDeletes
// named that the stub was not asked for.
//
// A script is what a test says the builder sends, and the success tests leave
// the cleanup a builder registers to be checked here rather than by an
// assertion of their own, since it runs after them. A test that already failed
// or skipped is left alone: the script it never reached is a consequence of
// how it ended, not a second finding.
func (s *stubGitLab) requireScriptsAsked() {
	if s.t.Failed() || s.t.Skipped() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Every GraphQL answer still queued is one nothing asked for, except the
	// last once it has answered: it repeats rather than being popped.
	if unasked := len(s.graphqlAnswers); unasked > 0 && (unasked > 1 || &s.graphqlAnswers[0] != s.graphqlLastAnswered) {
		s.t.Errorf("stub GitLab: GraphQL answers scripted and never asked for: %d, the first %.120s", unasked, s.graphqlAnswers[0])
	}
	if s.wantDeletes != nil && !slices.Equal(s.deletes, s.wantDeletes) {
		s.t.Errorf("stub GitLab: was asked to delete %q by the end of the test, want %q", s.deletes, s.wantDeletes)
	}
	for _, key := range slices.Sorted(maps.Keys(s.scripted)) {
		if !s.askedExact[key] {
			s.t.Errorf("stub GitLab: %s was scripted and never asked for", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(s.scriptedUnder)) {
		if !s.askedUnder[key] {
			s.t.Errorf("stub GitLab: every %s... was scripted and none was asked for", key)
		}
	}
}

// recordedRequests returns what the scripted route was sent, in order.
func (s *stubGitLab) recordedRequests() []stubRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]stubRequest(nil), s.requests...)
}

// recordedBranchReads returns the method of every branch read, in order.
func (s *stubGitLab) recordedBranchReads() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.branchReads...)
}

// The three shapes an answer takes: a body, an empty success, and a refusal.
func stubOK(body any) scriptedAnswer { return scriptedAnswer{status: http.StatusOK, body: body} }

func stubCreated(body any) scriptedAnswer {
	return scriptedAnswer{status: http.StatusCreated, body: body}
}

func stubNoContent() scriptedAnswer { return scriptedAnswer{status: http.StatusNoContent} }

func stubRefusal(status int, message string) scriptedAnswer {
	return scriptedAnswer{status: status, body: map[string]string{"message": message}}
}

// scriptedRoute answers from the script and records what it was sent.
//
// A request nothing scripted fails the test rather than answering a plausible
// empty object: a builder that reached an endpoint its recipe never meant to
// touch is exactly what these tests are for, and a silent 404 would read as
// the endpoint being absent.
func (s *stubGitLab) scriptedRoute(w http.ResponseWriter, r *http.Request) {
	recorded := stubRequest{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Body: map[string]any{}}
	if r.Body != nil {
		if raw, err := io.ReadAll(r.Body); err == nil && json.Valid(raw) {
			// A body that is a JSON array or scalar decodes into nothing,
			// which is the empty map the request already carries.
			_ = json.Unmarshal(raw, &recorded.Body)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.requests = append(s.requests, recorded)
	if s.branchAppearsAfterCommit && recorded.Method == http.MethodPost && strings.HasSuffix(recorded.Path, "/repository/commits") {
		s.branchMisses = 0
	}

	key := r.Method + " " + r.URL.Path
	scripted, held := s.scriptFor(key)
	if len(scripted) == 0 {
		s.t.Errorf("stub GitLab: nothing scripted for %s", key)
		writeError(w, http.StatusNotFound, "404 Not Found")
		return
	}
	answer := s.consume(held, scripted)
	if answer.status == http.StatusNoContent {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, answer.status, answer.body)
}

// nextStatus pops the next status of a sequence, keeping the last one.
func nextStatus(statuses *[]string) string {
	if len(*statuses) == 0 {
		return ""
	}
	status := (*statuses)[0]
	if len(*statuses) > 1 {
		*statuses = (*statuses)[1:]
	}
	return status
}

// statusError builds the structured error client-go returns for an HTTP
// refusal, with the request a real one carries so its message formats.
//
// The request is a literal rather than a built one: nothing sends it, and its
// message reads only the method and the URL.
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

// detachedStub starts a stub and hands back an Env whose client is pointed
// at it, for a test that drives a builder whole rather than only the half
// that takes a client.
func detachedStub(t *testing.T) (*stubGitLab, *harness.Env) {
	t.Helper()
	stub, client := newStubGitLab(t)
	return stub, harness.NewDetached(t, client)
}

// adminStub is detachedStub for a builder that needs an administrator: the
// Env says the run's token is one, as a probe of an administrator's would, so
// the builder goes on to its requests rather than skipping its test.
func adminStub(t *testing.T) (*stubGitLab, *harness.Env) {
	t.Helper()
	return configuredStub(t, nil, true)
}

// configuredStub is detachedStub with the run's settings and administrator
// flag given, for a builder that reads either.
func configuredStub(t *testing.T, settings map[string]string, admin bool) (*stubGitLab, *harness.Env) {
	t.Helper()
	stub, client := newStubGitLab(t)
	return stub, harness.NewDetachedWith(t, client, harness.Detached{
		Runtime:  harness.Runtime{Admin: admin, Username: "root", UserID: 1},
		Settings: settings,
	})
}

// requireSent fails the test unless the scripted route was sent exactly the
// given requests, each as "METHOD path", in order: what a builder put on the
// wire before its cleanup, which runs after the test's own assertions.
func requireSent(t *testing.T, stub *stubGitLab, want ...string) {
	t.Helper()
	if got := sentPaths(stub); !slices.Equal(got, want) {
		t.Fatalf("the builder sent %v, want %v", got, want)
	}
}

// isScopedName reports whether a name a builder made carries the prefix it
// was given and the run its Env belongs to, which is how the sweep recognizes
// what a run left behind.
func isScopedName(name, prefix string, e *harness.Env) bool {
	return strings.HasPrefix(name, prefix+"-") && strings.Contains(name, e.RunID())
}

// builderFatalEnv names the case [TestBuilderFatalCase_NamedByTheParent_RunsInAChildProcess]
// runs, and is set only by a parent test that expects that child to fail.
const builderFatalEnv = "E2E_FIXTURE_FATAL_CASE"

// builderFatalReturned is what a child prints when the builder it drove
// returned instead of ending its test, which is the one outcome a parent must
// tell apart from the failure it expects.
const builderFatalReturned = "the builder returned instead of failing its test"

// TestBuilderFatalCase_NamedByTheParent_RunsInAChildProcess runs the fatal
// case a parent test named, and skips when none did, which is every ordinary
// run.
func TestBuilderFatalCase_NamedByTheParent_RunsInAChildProcess(t *testing.T) {
	name := os.Getenv(builderFatalEnv)
	if name == "" {
		t.Skip("runs only as the child of a test that expects it to fail")
	}
	run, known := builderFatalCases[name]
	if !known {
		t.Fatalf("no fatal case is named %q", name)
	}
	run(t)
	t.Error(builderFatalReturned)
}

// runBuilderFatalCase runs one fatal case in a child test process and returns
// what the child printed, failing unless the child failed its test by ending
// it.
//
// A builder that cannot make what it was asked for calls t.Fatalf, which ends
// the test that called it, so the branch can be watched only from outside the
// process it ends. The child is this test binary asked for the one test
// above, and the coverage directory this process was given is handed on, so
// what the child executes is counted in the profile of the run that started
// it.
func runBuilderFatalCase(t *testing.T, name string) string {
	t.Helper()
	args := []string{"-test.run=^TestBuilderFatalCase_NamedByTheParent_RunsInAChildProcess$", "-test.count=1"}
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.gocoverdir=") {
			args = append(args, arg)
		}
	}
	// #nosec G204 G702 -- the binary is this test binary, and the arguments are
	// constants plus the coverage flag it was itself started with.
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = append(os.Environ(), builderFatalEnv+"="+name)
	out, err := cmd.CombinedOutput()
	if _, exited := errors.AsType[*exec.ExitError](err); !exited {
		t.Fatalf("the %q case did not fail its child test (%v):\n%s", name, err, out)
	}
	if strings.Contains(string(out), builderFatalReturned) {
		t.Fatalf("in the %q case %s:\n%s", name, builderFatalReturned, out)
	}
	return string(out)
}

// fatalRefusal is the answer the fatal cases refuse a request with: one no
// retry policy of the fixture library waits through, so the builder fails on
// the first attempt.
func fatalRefusal() scriptedAnswer { return stubRefusal(http.StatusForbidden, "403 Forbidden") }

// builderFatalCases drive each builder into the branch that fails the test
// calling it, against a stub that refuses the one request the builder cannot
// do without.
var builderFatalCases = map[string]func(t *testing.T){
	"group board": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() {
			stub.graphqlAnswers = []string{`{"data":{"createBoard":{"board":null,"errors":["Multiple boards are not available"]}}}`}
		})
		NewGroupBoard(e, Group{Path: "e2e-group"}, "board")
	},
	"board list limit": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() {
			stub.graphqlAnswers = []string{`{"data":{"boardListUpdateLimitMetrics":{"list":null,"errors":["List not found"]}}}`}
		})
		LimitBoardList(e, 5, "issue_weights", 4)
	},
	"environment": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/environments", fatalRefusal())
		NewEnvironment(e, Project{ID: 2}, "env")
	},
	"protected environment": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/protected_environments", fatalRefusal())
		NewProtectedEnvironment(e, Project{ID: 2}, Environment{ID: 5, Name: "env-run"}, 0)
	},
	"group protected environment": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/groups/2/protected_environments", fatalRefusal())
		NewGroupProtectedEnvironment(e, Group{ID: 2})
	},
	"deployment": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/deployments", fatalRefusal())
		NewDeployment(e, Project{ID: 2, DefaultBranch: "main"}, Environment{ID: 5, Name: "env-run"}, "0123456789abcdef")
	},
	"group label": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/groups/1/labels", fatalRefusal())
		NewGroupLabel(e, Group{ID: 1}, "label")
	},
	"group milestone": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/groups/1/milestones", fatalRefusal())
		NewGroupMilestone(e, Group{ID: 1}, "milestone")
	},
	"client project access": runClientAccessEnded,
	"pipeline": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodGet, "/api/v4/runners", stubOK([]map[string]any{{"id": 1, "description": "runner"}}))
		stub.answers(http.MethodPost, "/api/v4/projects/2/pipeline", fatalRefusal())
		NewPipeline(e, Project{ID: 2}, "main")
	},
	"pipeline without waiting": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/pipeline", fatalRefusal())
		NewPipelineNoWait(e, Project{ID: 2}, "feature")
	},
	"pipeline job": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodGet, "/api/v4/projects/2/pipelines/77/jobs", fatalRefusal())
		ManualPipelineJobID(e, Project{ID: 2}, 77)
	},
	"project snippet": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/snippets", fatalRefusal())
		NewProjectSnippet(e, Project{ID: 2})
	},
	"personal snippet": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/snippets", fatalRefusal())
		NewSnippet(e)
	},
	"world group": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/groups", fatalRefusal())
		buildWorld(e, &World{})
	},
	"world project": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		scriptWorldBuild(stub)
		stub.answers(http.MethodPost, "/api/v4/projects", fatalRefusal())
		buildWorld(e, &World{})
	},
	"world digest": func(t *testing.T) {
		t.Helper()
		shortWorldPipelineWaits(t)
		stub, e := detachedStub(t)
		scriptWorldBuild(stub)
		stub.configure(func() { delete(stub.state, "/api/v4/projects/2/labels/5") })
		buildWorld(e, &World{})
	},
	"pipeline wait": func(t *testing.T) {
		t.Helper()
		shortPipelinePolls(t)
		stub, e := detachedStub(t)
		stub.configure(func() { stub.pipelineStatuses = []string{"running"} })
		WaitForPipeline(e, Project{ID: 2}, 77, 200*time.Millisecond)
	},
	"pipeline default wait": func(t *testing.T) {
		t.Helper()
		shortPipelineWait(t, 300*time.Millisecond)
		stub, e := detachedStub(t)
		stub.configure(func() { stub.pipelineStatuses = []string{"running"} })
		WaitForPipeline(e, Project{ID: 2}, 77, 0)
	},
	"docker runner absent": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() { stub.runners = []*gl.Runner{{ID: 11, Description: "somebody-else"}} })
		DockerRunnerID(e)
	},
	"docker runner listing": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() { stub.refusals = map[string]int{"/api/v4/runners/all": http.StatusForbidden} })
		DockerRunnerID(e)
	},
	"failed job pipeline": func(t *testing.T) {
		t.Helper()
		shortFailedJobWait(t, 2*time.Second)
		stub, e := detachedStub(t)
		scriptFailedJob(stub)
		stub.answers(http.MethodPost, "/api/v4/projects/1/pipeline", fatalRefusal())
		NewFailedJob(e, failedJobProject)
	},
	"failed job wait": func(t *testing.T) {
		t.Helper()
		shortFailedJobWait(t, 100*time.Millisecond)
		stub, e := detachedStub(t)
		scriptFailedJob(stub)
		stub.answers(http.MethodGet, jobsPath, stubOK([]any{map[string]any{"id": 71, "name": "failing-fixture", "status": "running"}}))
		NewFailedJob(e, failedJobProject)
	},
	"vulnerable project pipeline": func(t *testing.T) {
		t.Helper()
		shortPipelineWait(t, 2*time.Second)
		shortVulnerabilityReportWait(t, 2*time.Second)
		stub, e := detachedStub(t)
		scriptVulnerableProject(stub, "failed", vulnerableReport)
		NewVulnerableProject(e)
	},
	"vulnerable project iid": func(t *testing.T) {
		t.Helper()
		shortPipelineWait(t, 2*time.Second)
		shortVulnerabilityReportWait(t, 2*time.Second)
		stub, e := detachedStub(t)
		scriptVulnerableProject(stub, "success", vulnerableReport)
		stub.configure(func() { stub.pipelineGoneAfter = 1 })
		NewVulnerableProject(e)
	},
	"vulnerable project report": func(t *testing.T) {
		t.Helper()
		shortPipelineWait(t, 2*time.Second)
		shortVulnerabilityReportWait(t, 2*time.Second)
		stub, e := detachedStub(t)
		scriptVulnerableProject(stub, "success", `{"errors":[{"message":"Field 'vulnerabilities' doesn't exist"}]}`)
		NewVulnerableProject(e)
	},
	"merge request branch never listed": func(t *testing.T) {
		t.Helper()
		shortBranchListedWait(t, 200*time.Millisecond)
		stub, e := detachedStub(t)
		stub.configure(func() { stub.branchMisses = 1 << 20 })
		stub.answers(http.MethodPost, "/api/v4/projects/2/merge_requests", branchMissingRefusal("source_branch"))
		NewMergeRequest(e, Project{ID: 2}, "feature", "main", "t")
	},
	"default branch commit refused": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.addProject(2, "proj", "user/proj")
		stub.configure(func() { stub.branchMisses = 1 << 20 })
		stub.answers(http.MethodPost, "/api/v4/projects/2/repository/commits", fatalRefusal())
		ensureDefaultBranch(e, Project{ID: 2, Name: "proj", Path: "user/proj", DefaultBranch: "main"}, 200*time.Millisecond)
	},
	"default branch never settles": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.addProject(2, "proj", "user/proj")
		// The commit is accepted but the branch is never readable, so the
		// re-read after creating it runs out of its wait.
		stub.configure(func() { stub.branchMisses = 1 << 20 })
		stub.answers(http.MethodPost, "/api/v4/projects/2/repository/commits", stubCreated(map[string]any{"id": "x", "short_id": "x"}))
		ensureDefaultBranch(e, Project{ID: 2, Name: "proj", Path: "user/proj", DefaultBranch: "main"}, 200*time.Millisecond)
	},
	"default branch read refused": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.addProject(2, "proj", "user/proj")
		// The branch read itself is refused with a 403, which is not a status
		// the wait polls through and no commit would cure, so the wait fails
		// with that error and no commit is attempted.
		stub.configure(func() {
			stub.refusals = map[string]int{"/api/v4/projects/2/repository/branches/main": http.StatusForbidden}
		})
		ensureDefaultBranch(e, Project{ID: 2, Name: "proj", Path: "user/proj", DefaultBranch: "main"}, 200*time.Millisecond)
	},
	"project access token": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/access_tokens", fatalRefusal())
		NewProjectAccessToken(e, Project{ID: 2})
	},
	"project badge": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/badges", fatalRefusal())
		NewProjectBadge(e, Project{ID: 2})
	},
	"deploy key": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/deploy_keys", fatalRefusal())
		NewDeployKey(e, Project{ID: 2})
	},
	"project deploy token": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/projects/2/deploy_tokens", fatalRefusal())
		NewProjectDeployToken(e, Project{ID: 2})
	},
	"assign merge request": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPut, "/api/v4/projects/2/merge_requests/3", fatalRefusal())
		AssignMergeRequest(e, Project{ID: 2}, 3, User{ID: 7, Username: "u7"})
	},
	"review merge request": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPut, "/api/v4/projects/2/merge_requests/3", fatalRefusal())
		ReviewMergeRequest(e, Project{ID: 2}, 3, 7)
	},
	"assign issue": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPut, "/api/v4/projects/2/issues/3", fatalRefusal())
		AssignIssue(e, Project{ID: 2}, 3, User{ID: 7, Username: "u7"})
	},
	"pipeline schedule":        refusedCreate(http.MethodPost, "/api/v4/projects/2/pipeline_schedules", func(e *harness.Env) { NewPipelineSchedule(e, Project{ID: 2}) }),
	"pipeline trigger":         refusedCreate(http.MethodPost, "/api/v4/projects/2/triggers", func(e *harness.Env) { NewPipelineTrigger(e, Project{ID: 2}) }),
	"push rule":                refusedCreate(http.MethodPost, "/api/v4/projects/2/push_rule", func(e *harness.Env) { NewProjectPushRule(e, Project{ID: 2}) }),
	"wiki page":                refusedCreate(http.MethodPost, "/api/v4/projects/2/wikis", func(e *harness.Env) { NewWikiPage(e, Project{ID: 2}) }),
	"tag":                      refusedCreate(http.MethodPost, "/api/v4/projects/2/repository/tags", func(e *harness.Env) { NewTag(e, Project{ID: 2}) }),
	"project runner":           refusedCreate(http.MethodPost, "/api/v4/user/runners", func(e *harness.Env) { NewProjectRunner(e, Project{ID: 2}) }),
	"external status check":    refusedCreate(http.MethodPost, "/api/v4/projects/2/external_status_checks", func(e *harness.Env) { NewExternalStatusCheck(e, Project{ID: 2}) }),
	"draft note":               refusedCreate(http.MethodPost, "/api/v4/projects/2/merge_requests/3/draft_notes", func(e *harness.Env) { NewDraftNote(e, Project{ID: 2}, 3) }),
	"merge request discussion": refusedCreate(http.MethodPost, "/api/v4/projects/2/merge_requests/3/discussions", func(e *harness.Env) { NewMergeRequestDiscussion(e, Project{ID: 2}, 3) }),
	"commit discussion": refusedCreate(http.MethodPost, "/api/v4/projects/2/repository/commits/0123456789abcdef/discussions", func(e *harness.Env) {
		NewCommitDiscussion(e, Project{ID: 2}, "0123456789abcdef")
	}),
	"feature flag":        refusedCreate(http.MethodPost, "/api/v4/projects/2/feature_flags", func(e *harness.Env) { NewProjectFeatureFlag(e, Project{ID: 2}) }),
	"project hook":        refusedCreate(http.MethodPost, "/api/v4/projects/2/hooks", func(e *harness.Env) { NewProjectHook(e, Project{ID: 2}) }),
	"release":             refusedCreate(http.MethodPost, "/api/v4/projects/2/repository/tags", func(e *harness.Env) { NewRelease(e, Project{ID: 2}, "rel") }),
	"geo site":            refusedCreate(http.MethodPost, "/api/v4/geo_sites", func(e *harness.Env) { NewGeoSite(e) }),
	"broadcast message":   refusedAdminCreate(http.MethodPost, "/api/v4/broadcast_messages", func(e *harness.Env) { NewBroadcastMessage(e) }),
	"merge request award": refusedCreate(http.MethodPost, "/api/v4/projects/2/merge_requests/3/award_emoji", func(e *harness.Env) { NewMergeRequestAward(e, Project{ID: 2}, 3) }),
	"issue award":         refusedCreate(http.MethodPost, "/api/v4/projects/2/issues/3/award_emoji", func(e *harness.Env) { NewIssueAward(e, Project{ID: 2}, 3) }),
	"project ci variable": refusedCreate(http.MethodPost, "/api/v4/projects/2/variables", func(e *harness.Env) { NewProjectCIVariable(e, Project{ID: 2}) }),
	"instance ci variable": func(t *testing.T) {
		t.Helper()
		stub, e := adminStub(t)
		stub.answers(http.MethodPost, "/api/v4/admin/ci/variables", fatalRefusal())
		stub.answersUnder(http.MethodDelete, "/api/v4/admin/ci/variables/", stubNoContent())
		NewInstanceCIVariable(e)
	},
	"custom emoji": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() {
			stub.graphqlAnswers = []string{`{"data":{"createCustomEmoji":{"customEmoji":null,"errors":["Name has already been taken"]}}}`}
		})
		NewCustomEmoji(e, Group{Path: "e2e-group"})
	},
	"group ssh certificate":   refusedCreate(http.MethodPost, "/api/v4/groups/2/ssh_certificates", func(e *harness.Env) { NewGroupSSHCertificate(e, Group{ID: 2}) }),
	"member role":             refusedCreate(http.MethodPost, "/api/v4/member_roles", func(e *harness.Env) { NewMemberRole(e) }),
	"group wiki page":         refusedCreate(http.MethodPost, "/api/v4/groups/2/wikis", func(e *harness.Env) { NewGroupWikiPage(e, Group{ID: 2}) }),
	"group protected branch":  refusedCreate(http.MethodPost, "/api/v4/groups/2/protected_branches", func(e *harness.Env) { NewGroupProtectedBranch(e, Group{ID: 2}) }),
	"ldap link":               refusedCreate(http.MethodPost, "/api/v4/groups/2/ldap_group_links", func(e *harness.Env) { NewGroupLDAPLink(e, Group{ID: 2}) }),
	"project service account": refusedCreate(http.MethodPost, "/api/v4/projects/2/service_accounts", func(e *harness.Env) { NewProjectServiceAccount(e, Project{ID: 2}) }),
	"group service account":   refusedCreate(http.MethodPost, "/api/v4/groups/2/service_accounts", func(e *harness.Env) { NewGroupServiceAccount(e, Group{ID: 2}) }),
	"project member": refusedCreate(http.MethodPost, "/api/v4/projects/2/members", func(e *harness.Env) {
		AddProjectMember(e, Project{ID: 2}, User{ID: 7, Username: "u7"}, gl.DeveloperPermissions)
	}),
	"group member": refusedCreate(http.MethodPost, "/api/v4/groups/2/members", func(e *harness.Env) {
		AddGroupMember(e, Group{ID: 2}, User{ID: 7, Username: "u7"}, gl.DeveloperPermissions)
	}),
	"group":                refusedCreate(http.MethodPost, "/api/v4/groups", func(e *harness.Env) { NewGroup(e) }),
	"project":              refusedCreate(http.MethodPost, "/api/v4/projects", func(e *harness.Env) { NewProject(e) }),
	"feature listing":      refusedCreate(http.MethodGet, "/api/v4/features", func(e *harness.Env) { ReadFeature(e, "e2e_fatal_read") }),
	"feature definitions":  refusedCreate(http.MethodGet, "/api/v4/features/definitions", func(e *harness.Env) { FeatureDefined(e, "e2e_fatal_defined") }),
	"unrestorable feature": runUnrestorableFeature,
	"pinned feature":       runRefusedPin,
	"seed id":              runUnreadableSeed,
	"mirror target token": func(t *testing.T) {
		t.Helper()
		MirrorTargetURL(fatalSettingsEnv(t, nil), Project{Path: "group/target"})
	},
	"mirror target address": runUnusableMirrorTarget,
	"license unreadable":    runUnreadableLicense,
	"transport scheme":      runTransport("ftp://gitlab.example/alerts/notify.json"),
	"transport clear text":  runTransport("http://gitlab.invalid/alerts/notify.json"),
	"transport unparsable":  runTransport("http://[::1/alerts"),
	"user":                  refusedAdminCreate(http.MethodPost, "/api/v4/users", func(e *harness.Env) { NewUser(e, "member") }),
	"personal token":        refusedAdminCreate(http.MethodPost, "/api/v4/users/7/personal_access_tokens", func(e *harness.Env) { NewToken(e, User{ID: 7}) }),
	"group token": refusedCreate(http.MethodPost, "/api/v4/groups/5/access_tokens", func(e *harness.Env) {
		NewGroupToken(e, Group{ID: 5}, gl.MaintainerPermissions)
	}),
	"ssh key":           refusedAdminCreate(http.MethodPost, "/api/v4/users/7/keys", func(e *harness.Env) { NewSSHKey(e, User{ID: 7}) }),
	"iteration cadence": runIteration(`{"errors":[{"message":"Cadences are disabled"}]}`),
	"iteration cadence id": runIteration(
		`{"data":{"iterationCadenceCreate":{"iterationCadence":{"id":""},"errors":[]}}}`,
	),
	"iteration create": runIteration(cadenceCreated, `{"errors":[{"message":"Group not found"}]}`),
	"iteration refused": runIteration(cadenceCreated,
		`{"data":{"iterationCreate":{"iteration":null,"errors":["Dates overlap"]}}}`),
	"iteration id": runIteration(cadenceCreated,
		`{"data":{"iterationCreate":{"iteration":{"id":"","iid":"3"},"errors":[]}}}`),
	"iteration iid": runIteration(cadenceCreated,
		`{"data":{"iterationCreate":{"iteration":{"id":"gid://gitlab/Iteration/9","iid":"x"},"errors":[]}}}`),
	"issue iteration":         runIssueIteration(`{"errors":[{"message":"Issue not found"}]}`),
	"issue iteration refused": runIssueIteration(`{"data":{"issueSetIteration":{"issue":null,"errors":["Iteration is closed"]}}}`),
	"issue iteration dropped": runIssueIteration(
		`{"data":{"issueSetIteration":{"issue":{"iteration":{"id":"gid://gitlab/Iteration/8"}},"errors":[]}}}`,
	),
	"epic":                runEpicBuilder(func(e *harness.Env) { NewEpic(e, Group{Path: "e2e-group"}, "roadmap") }, `{"errors":[{"message":"Epics are not available"}]}`),
	"epic note":           runEpicNote(`{"errors":[{"message":"Noteable not found"}]}`),
	"epic note refused":   runEpicNote(`{"data":{"createNote":{"note":null,"errors":["Note is too long"]}}}`),
	"epic note no thread": runEpicNote(`{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/91","discussion":null},"errors":[]}}}`),
	"epic note id":        runEpicNote(`{"data":{"createNote":{"note":{"id":"gid://gitlab/Note/","discussion":{"id":"d"}},"errors":[]}}}`),
	"epic child read":     runEpicChild(`{"errors":[{"message":"Work item not found"}]}`),
	"epic child":          runEpicChild(issueAsWorkItem, `{"errors":[{"message":"Hierarchy is invalid"}]}`),
	"epic child refused":  runEpicChild(issueAsWorkItem, `{"data":{"workItemUpdate":{"workItem":null,"errors":["Already a child"]}}}`),
	"issue":               refusedCreate(http.MethodPost, "/api/v4/projects/2/issues", func(e *harness.Env) { NewIssue(e, Project{ID: 2}, "a bug") }),
	"label":               refusedCreate(http.MethodPost, "/api/v4/projects/2/labels", func(e *harness.Env) { NewLabel(e, Project{ID: 2}, "triage") }),
	"milestone":           refusedCreate(http.MethodPost, "/api/v4/projects/2/milestones", func(e *harness.Env) { NewMilestone(e, Project{ID: 2}, "sprint") }),
	"job token scope":     refusedCreate(http.MethodPatch, "/api/v4/projects/2/job_token_scope", func(e *harness.Env) { NewJobTokenScope(e, Project{ID: 2}, Project{ID: 3}) }),
	"merge trains":        func(t *testing.T) { t.Helper(); _, e := detachedStub(t); EnableMergeTrains(e, Project{ID: 2}) },
	"author approval":     refusedCreate(http.MethodPost, "/api/v4/projects/2/approvals", func(e *harness.Env) { AllowAuthorApproval(e, Project{ID: 2}) }),
	"mergeable approvals": runMergeableApprovalsRefused,
	"merge train switches": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		scriptMergeTrain(stub, nil)
		NewMergeTrain(e)
	},
	"project mirror":         runRefusedMirror,
	"alert integration":      runAlert(`{"errors":[{"message":"Project not found"}]}`, nil),
	"alert refused":          runAlert(`{"data":{"httpIntegrationCreate":{"integration":null,"errors":["Limit reached"]}}}`, nil),
	"alert no address":       runAlert(`{"data":{"httpIntegrationCreate":{"integration":{"url":"","token":""},"errors":[]}}}`, nil),
	"alert notify refused":   runAlert("", &scriptedAnswer{status: http.StatusUnprocessableEntity, body: map[string]string{"message": "invalid payload"}}),
	"alert notify no alert":  runAlert("", &scriptedAnswer{status: http.StatusOK, body: []any{}}),
	"alert notify unreached": runUnreachedAlert,
	"commit file":            runCommitFile(fatalRefusal()),
	"commit file read":       runCommitFile(stubRefusal(http.StatusBadRequest, "A file with this name already exists")),
	"commit file update":     runCommitFileUpdate,
	"branch":                 refusedCreate(http.MethodPost, "/api/v4/projects/2/repository/branches", func(e *harness.Env) { NewBranch(e, Project{ID: 2, DefaultBranch: "trunk"}, "feature") }),
	"fine-grained token":     runRefusedFineGrainedToken,
	"shared world":           runAbortedSharedWorld,
	"terraform push token": func(t *testing.T) {
		t.Helper()
		PushTerraformState(fatalSettingsEnv(t, nil), Project{ID: 2}, "e2e-state", 1)
	},
	"terraform lock token": func(t *testing.T) {
		t.Helper()
		LockTerraformState(fatalSettingsEnv(t, nil), Project{ID: 2}, "e2e-state")
	},
	"terraform push refused": runTerraform(http.StatusUnprocessableEntity, func(e *harness.Env) { PushTerraformState(e, Project{ID: 2}, "e2e-state", 1) }),
	"terraform lock refused": runTerraform(http.StatusForbidden, func(e *harness.Env) { LockTerraformState(e, Project{ID: 2}, "e2e-state") }),
	"terraform unlock refused": func(t *testing.T) {
		t.Helper()
		stub, e := configuredStub(t, map[string]string{SettingGitLabToken: "glpat-tf"}, false)
		stub.answersUnder(http.MethodPost, "/api/v4/projects/2/terraform/state/", stubOK(map[string]any{}))
		stub.answersUnder(http.MethodDelete, "/api/v4/projects/2/terraform/state/", stubRefusal(http.StatusConflict, "held by another lock"))
		PushTerraformStateUnderLock(e, Project{ID: 2}, "e2e-state", 1)
	},
	"rest probe": runUnansweredProbe,
	"graphql probe": func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() { stub.graphqlAnswers = []string{"not json"} })
		ProbeGraphQL(e, Token{}, "query { currentUser { id } }", nil)
	},
}

// refusedCreate is the fatal case of a builder whose first request is the one
// it cannot do without: the stub refuses that request, and the builder is
// driven on a detached Env.
func refusedCreate(method, path string, build func(e *harness.Env)) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(method, path, fatalRefusal())
		build(e)
	}
}

// refusedAdminCreate is refusedCreate for a builder that needs an
// administrator, driven on an Env that says the run's token is one.
func refusedAdminCreate(method, path string, build func(e *harness.Env)) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := adminStub(t)
		stub.answers(method, path, fatalRefusal())
		build(e)
	}
}

// fatalSettingsEnv is a detached Env carrying the given settings, for a fatal
// case of a reader that answers from the run's configuration.
func fatalSettingsEnv(t *testing.T, settings map[string]string) *harness.Env {
	t.Helper()
	_, e := configuredStub(t, settings, false)
	return e
}

// runUnrestorableFeature pins a flag rolled out by percentage, which the
// fixture could not put back.
func runUnrestorableFeature(t *testing.T) {
	t.Helper()
	stub, e := detachedStub(t)
	stub.answers(http.MethodGet, "/api/v4/features", stubOK([]any{map[string]any{
		"name": "e2e_fatal_percentage", "gates": []any{map[string]any{"key": "percentage_of_time", "value": 25}},
	}}))
	PinFeature(e, "e2e_fatal_percentage", true)
}

// runRefusedPin pins an unlisted flag GitLab will not set; the put-back the
// pin registered first is answered, so the only failure is the set.
func runRefusedPin(t *testing.T) {
	t.Helper()
	stub, e := detachedStub(t)
	stub.answers(http.MethodGet, "/api/v4/features", stubOK([]any{}))
	stub.answers(http.MethodPost, "/api/v4/features/e2e_fatal_pin", fatalRefusal())
	stub.answers(http.MethodDelete, "/api/v4/features/e2e_fatal_pin", stubNoContent())
	PinFeature(e, "e2e_fatal_pin", true)
}

// runUnreadableSeed reads a user seed the orchestrator wrote as something
// other than a number.
func runUnreadableSeed(t *testing.T) {
	t.Helper()
	e := fatalSettingsEnv(t, map[string]string{
		seedKey(SeedPendingApproveUserID, "detached", harness.SurfaceDynamic): "abc",
	})
	PendingApprovalUsers(e, harness.SurfaceDynamic)
}

// runUnusableMirrorTarget builds a mirror target from an internal address
// that names no scheme.
func runUnusableMirrorTarget(t *testing.T) {
	t.Helper()
	e := fatalSettingsEnv(t, map[string]string{SettingGitLabToken: "glpat-mirror", SettingInternalGitLabURL: "gitlab.internal"})
	MirrorTargetURL(e, Project{Path: "group/target"})
}

// runUnreadableLicense reads a license setting that names a directory.
func runUnreadableLicense(t *testing.T) {
	t.Helper()
	CachedEnterpriseLicense(fatalSettingsEnv(t, map[string]string{SettingEnterpriseLicenseFile: t.TempDir()}))
}

// runTransport asks whether a credential may be sent to raw.
func runTransport(raw string) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		requireConfidentialTransport(fatalSettingsEnv(t, nil), raw, "the alert endpoint")
	}
}

// runIteration builds an iteration against the given GraphQL answers.
func runIteration(answers ...string) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() { stub.graphqlAnswers = answers })
		NewIteration(e, Group{ID: 5, Path: "e2e-group"})
	}
}

// runIssueIteration assigns issue #4 to an iteration against one answer.
func runIssueIteration(answer string) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() { stub.graphqlAnswers = []string{answer} })
		AssignIssueIteration(e, Project{Path: "group/project"}, Issue{IID: 4}, Iteration{GID: "gid://gitlab/Iteration/9"})
	}
}

// runEpicBuilder drives one epic builder against the given GraphQL answers.
func runEpicBuilder(build func(e *harness.Env), answers ...string) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.configure(func() { stub.graphqlAnswers = answers })
		build(e)
	}
}

// runEpicNote writes a note on epic &5 against one answer.
func runEpicNote(answer string) func(t *testing.T) {
	return runEpicBuilder(func(e *harness.Env) { NewEpicNote(e, Epic{ID: 77, IID: 5, GroupPath: "e2e-group"}) }, answer)
}

// runEpicChild assigns issue #4 to epic &5 against the given answers.
func runEpicChild(answers ...string) func(t *testing.T) {
	return runEpicBuilder(func(e *harness.Env) {
		AssignIssueToEpic(e, Epic{ID: 77, IID: 5}, Project{Path: "group/project"}, Issue{IID: 4})
	}, answers...)
}

// runMergeableApprovalsRefused opens a merge request whose approval
// requirement GitLab refuses to clear for a reason that is not the absence of
// the feature.
func runMergeableApprovalsRefused(t *testing.T) {
	t.Helper()
	stub, e := detachedStub(t)
	stub.answers(http.MethodPost, "/api/v4/projects/1/merge_requests", stubCreated(map[string]any{"iid": 2}))
	stub.configure(func() { stub.mergeStatuses = []string{"mergeable"} })
	stub.answers(http.MethodPost, "/api/v4/projects/1/merge_requests/2/approvals",
		stubRefusal(http.StatusUnprocessableEntity, "422 Unprocessable Entity"))
	NewMergeableMergeRequest(e, Project{ID: 1}, "feature", "main", "t")
}

// runRefusedMirror makes the mirror's target and has GitLab refuse the mirror.
func runRefusedMirror(t *testing.T) {
	t.Helper()
	stub, e := configuredStub(t, map[string]string{SettingGitLabToken: "glpat-mirror"}, false)
	stub.addProject(14, "mirrortarget", "root/mirrortarget")
	stub.answers(http.MethodPost, "/api/v4/projects", stubCreated(map[string]any{
		"id": 14, "name": "mirrortarget", "path_with_namespace": "root/mirrortarget", "default_branch": "main",
	}))
	stub.answers(http.MethodPost, "/api/v4/projects/13/remote_mirrors", fatalRefusal())
	NewProjectMirror(e, Project{ID: 13})
}

// runAlert seeds an alert against one integration answer, the stub's own
// integration when it is empty, and the notify answer when there is one.
func runAlert(integration string, notify *scriptedAnswer) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		if integration == "" {
			integration = alertIntegration(stub)
		}
		stub.configure(func() { stub.graphqlAnswers = []string{integration} })
		if notify != nil {
			stub.answers(http.MethodPost, "/api/v4/alerts/notify.json", *notify)
		}
		SeedAlert(e, Project{Path: "group/proj"})
	}
}

// runUnreachedAlert seeds an alert whose integration names an address nothing
// answers.
func runUnreachedAlert(t *testing.T) {
	t.Helper()
	stub, e := detachedStub(t)
	address := netfixture.DeadEndpoint(t) + "/alerts/notify.json"
	stub.configure(func() {
		stub.graphqlAnswers = []string{`{"data":{"httpIntegrationCreate":{"integration":{"url":"` + address +
			`","token":"alert-token"},"errors":[]}}}`}
	})
	SeedAlert(e, Project{Path: "group/proj"})
}

// runCommitFile commits README.md against one answer, and a file read GitLab
// refuses after it.
func runCommitFile(commit scriptedAnswer) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, commitsPath, commit)
		stub.answers(http.MethodGet, readmePath, fatalRefusal())
		CommitFile(e, Project{ID: 2, DefaultBranch: "main"}, "feature", "README.md", "hello\n", "add the readme")
	}
}

// runCommitFileUpdate commits README.md over a file with other content and
// has GitLab refuse the update.
func runCommitFileUpdate(t *testing.T) {
	t.Helper()
	stub, e := detachedStub(t)
	stub.answers(http.MethodPost, commitsPath, stubRefusal(http.StatusBadRequest, "A file with this name already exists"), fatalRefusal())
	stub.answers(http.MethodGet, readmePath, fileAnswer("other\n", "fedcba9876543210"))
	CommitFile(e, Project{ID: 2, DefaultBranch: "main"}, "feature", "README.md", "hello\n", "add the readme")
}

// runRefusedFineGrainedToken mints the creating token and sees the project,
// and has GitLab refuse the fine-grained token itself.
func runRefusedFineGrainedToken(t *testing.T) {
	t.Helper()
	stub, e := adminStub(t)
	stub.addProject(7, "proj", "group/proj")
	stub.answers(http.MethodPost, "/api/v4/users/21/personal_access_tokens", stubCreated(map[string]any{"id": 51, "token": "glpat-creator"}))
	stub.answers(http.MethodDelete, "/api/v4/personal_access_tokens/51", stubNoContent())
	stub.answers(http.MethodPost, "/api/v4/user/personal_access_tokens", fatalRefusal())
	NewFineGrainedToken(e, User{ID: 21}, GranularScope{Access: AccessSelectedMemberships, ProjectIDs: []int64{7}})
}

// runAbortedSharedWorld asks for the World twice in one process: the first
// ask fails its build, in a subtest of its own, and the second is told so.
func runAbortedSharedWorld(t *testing.T) {
	t.Helper()
	t.Run("first ask", func(t *testing.T) {
		stub, e := detachedStub(t)
		stub.answers(http.MethodPost, "/api/v4/groups", fatalRefusal())
		SharedWorld(e)
	})
	_, e := detachedStub(t)
	SharedWorld(e)
}

// runTerraform drives one raw-backend builder against a backend that answers
// every request with status.
func runTerraform(status int, build func(e *harness.Env)) func(t *testing.T) {
	return func(t *testing.T) {
		t.Helper()
		stub, e := configuredStub(t, map[string]string{SettingGitLabToken: "glpat-tf"}, false)
		stub.answersUnder(http.MethodPost, "/api/v4/projects/2/terraform/state/", stubRefusal(status, "refused by the backend"))
		build(e)
	}
}

// runUnansweredProbe probes an instance nothing answers on.
func runUnansweredProbe(t *testing.T) {
	t.Helper()
	client, err := gitlabclient.NewClientWithToken(netfixture.DeadEndpoint(t), stubToken, false)
	if err != nil {
		t.Fatalf("building a client for the dead endpoint: %v", err)
	}
	ProbeREST(harness.NewDetached(t, client), Token{Value: "glpat-probe"}, http.MethodGet, "projects/2", nil)
}

// TestBuilders_Refused_FailTheirTestNamingWhatTheyWereMaking checks the
// branch every builder ends in when GitLab will not make what it asked for:
// the test that called it fails, and the failure names the object, the place
// it was to be made in and GitLab's reason, which is all a reader of a failed
// run has to go on.
func TestBuilders_Refused_FailTheirTestNamingWhatTheyWereMaking(t *testing.T) {
	cases := []struct {
		name string
		want []string
	}{
		{name: "group board", want: []string{"creating a board in group e2e-group: GitLab refused the board: Multiple boards are not available"}},
		{name: "board list limit", want: []string{"limiting board list 5 to 4 by issue_weights: GitLab refused the limit: List not found"}},
		{name: "environment", want: []string{`creating environment "env-`, `in project 2: `, "403"}},
		{name: "protected environment", want: []string{`protecting environment "env-run" of project 2: `, "403"}},
		{name: "group protected environment", want: []string{`protecting environment "staging" of group 2: `, "403"}},
		{name: "deployment", want: []string{`creating a deployment of 01234567 into "env-run" in project 2: `, "403"}},
		{name: "group label", want: []string{`creating group label "label-`, `in group 1: `, "403"}},
		{name: "group milestone", want: []string{`creating group milestone "milestone-`, `in group 1: `, "403"}},
		{name: "client project access", want: []string{"waiting for the client to read projects [7 8]: ", "context canceled"}},
		{name: "pipeline", want: []string{`creating a pipeline on "main" in project 2: `, "403"}},
		{name: "pipeline without waiting", want: []string{`creating a pipeline on "feature" in project 2: `, "403"}},
		{name: "pipeline job", want: []string{"pipeline 77 in project 2 grew no job named " + ManualJobName + " within ", "403"}},
		{name: "project snippet", want: []string{`creating project snippet "snippet-`, `in project 2: `, "403"}},
		{name: "personal snippet", want: []string{`creating snippet "snippet-`, "403"}},
		{name: "world group", want: []string{"building the World: creating its group: ", "403"}},
		{name: "world project", want: []string{"building the World: creating its project: ", "403"}},
		{name: "world digest", want: []string{"building the World: reading it back for its digest: reading label 5 of project 2"}},
		{name: "pipeline wait", want: []string{"pipeline 77 in project 2 did not reach a terminal status within 200ms (last status: running)"}},
		{name: "pipeline default wait", want: []string{"pipeline 77 in project 2 did not reach a terminal status within 300ms (last status: running)"}},
		{name: "docker runner absent", want: []string{`no instance runner is described "` + DockerRunnerDescription + `"; 1 runner(s) listed`}},
		{name: "docker runner listing", want: []string{"listing the instance runners: ", "403"}},
		{name: "failed job pipeline", want: []string{"creating a pipeline for the failing job in project 1: ", "403"}},
		{name: "failed job wait", want: []string{"waiting for a failed job in pipeline 5 of project 1: "}},
		{name: "vulnerable project pipeline", want: []string{"the SAST report pipeline 77 of " + vulnerableProjectPath + " ended failed, want success"}},
		{name: "vulnerable project iid", want: []string{"reading pipeline 77 for its iid: ", "404"}},
		{name: "vulnerable project report", want: []string{
			"pipeline 77 published a SAST report and GitLab's own vulnerability report of " + vulnerableProjectPath + " holds nothing after ",
			"GitLab refused the document: Field 'vulnerabilities' doesn't exist",
		}},
		{name: "merge request branch never listed", want: []string{
			`creating a merge request "feature" -> "main" in project 2: create merge request failed after 1 attempt(s): `,
			"source_branch: [does not exist]",
			`HEAD of branch "feature" in project 2: HTTP 404`,
		}},
		{name: "default branch commit refused", want: []string{
			`creating the default branch "main" of project 2 from a commit: `, "403",
		}},
		{name: "default branch never settles", want: []string{
			`waiting for branch "main" of project 2 after creating it from a commit: `,
		}},
		{name: "default branch read refused", want: []string{
			`waiting for default branch "main" of project 2: `, "403",
		}},
		{name: "project access token", want: []string{`creating project access token "pat-`, "in project 2: ", "403"}},
		{name: "project badge", want: []string{`creating badge "badge-`, "in project 2: ", "403"}},
		{name: "deploy key", want: []string{`adding deploy key "deploykey-`, "to project 2: ", "403"}},
		{name: "project deploy token", want: []string{`creating deploy token "deploytoken-`, "in project 2: ", "403"}},
		{name: "assign merge request", want: []string{"assigning merge request !3 to u7: ", "403"}},
		{name: "review merge request", want: []string{"asking [7] to review merge request !3: ", "403"}},
		{name: "assign issue", want: []string{"assigning issue #3 to u7: ", "403"}},
		{name: "pipeline schedule", want: []string{`creating pipeline schedule "schedule-`, "in project 2: ", "403"}},
		{name: "pipeline trigger", want: []string{`creating pipeline trigger "trigger-`, "in project 2: ", "403"}},
		{name: "push rule", want: []string{"creating the push rule of project 2: ", "403"}},
		{name: "wiki page", want: []string{`creating wiki page "wiki-`, "in project 2: ", "403"}},
		{name: "tag", want: []string{`creating tag "tag-`, "in project 2: ", "403"}},
		{name: "project runner", want: []string{"creating a runner for project 2: ", "403"}},
		{name: "external status check", want: []string{`creating status check "statuscheck-`, "in project 2: ", "403"}},
		{name: "draft note", want: []string{"writing a draft note on merge request !3 of project 2: ", "403"}},
		{name: "merge request discussion", want: []string{"opening a discussion on merge request !3 of project 2: ", "403"}},
		{name: "commit discussion", want: []string{"opening a discussion on commit 01234567 of project 2: ", "403"}},
		{name: "feature flag", want: []string{`creating feature flag "flag-`, "in project 2: ", "403"}},
		{name: "project hook", want: []string{"adding a webhook to project 2: ", "403"}},
		{name: "release", want: []string{`creating a release on tag "rel-`, "in project 2: ", `creating tag "rel-`, "403"}},
		{name: "geo site", want: []string{`registering Geo site "geo-`, "403"}},
		{name: "broadcast message", want: []string{"creating a broadcast message: ", "403"}},
		{name: "merge request award", want: []string{`awarding "` + AwardEmojiName + `" on merge request !3 of project 2: `, "403"}},
		{name: "issue award", want: []string{`awarding "` + AwardEmojiName + `" on issue #3 of project 2: `, "403"}},
		{name: "project ci variable", want: []string{`creating project CI variable "E2E_PROJECT_`, "403"}},
		{name: "instance ci variable", want: []string{`creating instance CI variable "E2E_INSTANCE_`, "403"}},
		{name: "custom emoji", want: []string{
			`creating custom emoji "` + customEmojiName + `" in group e2e-group: `,
			"GitLab refused the emoji: Name has already been taken",
		}},
		{name: "group ssh certificate", want: []string{`creating SSH certificate "sshcert-`, "in group 2: ", "403"}},
		{name: "member role", want: []string{`creating instance member role "role-`, "403"}},
		{name: "group wiki page", want: []string{`creating wiki page "groupwiki-`, "in group 2: ", "403"}},
		{name: "group protected branch", want: []string{`protecting branch "protected-`, "of group 2: ", "403"}},
		{name: "ldap link", want: []string{`adding LDAP link "cn-`, "to group 2: ", "403"}},
		{name: "project service account", want: []string{`creating service account "svcacct-`, "in project 2: ", "403"}},
		{name: "group service account", want: []string{`creating service account "svcacct-`, "in group 2: ", "403"}},
		{name: "project member", want: []string{"adding user u7 to project 2: ", "403"}},
		{name: "group member", want: []string{"adding user u7 to group 2: ", "403"}},
		{name: "group", want: []string{"creating the group fixture: ", "403"}},
		{name: "project", want: []string{"creating the project fixture: ", "403"}},
		{name: "feature listing", want: []string{"listing the instance feature flags: ", "403"}},
		{name: "feature definitions", want: []string{"listing the instance feature definitions: ", "403"}},
		{name: "unrestorable feature", want: []string{"feature flag e2e_fatal_percentage is rolled out by percentage or actor"}},
		{name: "pinned feature", want: []string{"setting feature flag e2e_fatal_pin to true: ", "403"}},
		{name: "seed id", want: []string{`seed E2E_PENDING_APPROVE_USER_ID_DETACHED_DYNAMIC is "abc"`}},
		{name: "mirror target token", want: []string{SettingGitLabToken + " is required to configure a mirror target"}},
		{name: "mirror target address", want: []string{"building the mirror target URL: ", "names no scheme or host"}},
		{name: "license unreadable", want: []string{"reading the cached Enterprise license: "}},
		{name: "transport scheme", want: []string{`the alert endpoint: refusing to send a credential over "ftp"`}},
		{name: "transport clear text", want: []string{"the alert endpoint: refusing to send a credential in clear text to http://gitlab.invalid/"}},
		{name: "transport unparsable", want: []string{"the alert endpoint: parsing "}},
		{name: "user", want: []string{`creating user "member-`, "403"}},
		{name: "personal token", want: []string{"minting a token for user 7: ", "403"}},
		{name: "group token", want: []string{"minting a group token in group 5: ", "403"}},
		{name: "ssh key", want: []string{"adding an SSH key to user 7: ", "403"}},
		{name: "iteration cadence", want: []string{"creating an iteration cadence in group e2e-group: ", "Cadences are disabled"}},
		{name: "iteration cadence id", want: []string{"the iteration cadence in group e2e-group was created with no ID"}},
		{name: "iteration create", want: []string{"creating an iteration in cadence gid://gitlab/Iterations::Cadence/4: ", "Group not found"}},
		{name: "iteration refused", want: []string{"GitLab refused the iteration in cadence gid://gitlab/Iterations::Cadence/4: Dates overlap"}},
		{name: "iteration id", want: []string{"the iteration in cadence gid://gitlab/Iterations::Cadence/4 was created with no ID"}},
		{name: "iteration iid", want: []string{`the iteration gid://gitlab/Iteration/9 reports the iid "x", which is not a number`}},
		{name: "issue iteration", want: []string{"assigning issue #4 of group/project to iteration gid://gitlab/Iteration/9: ", "Issue not found"}},
		{name: "issue iteration refused", want: []string{"GitLab refused to put issue #4 of group/project into iteration gid://gitlab/Iteration/9: Iteration is closed"}},
		{name: "issue iteration dropped", want: []string{"issue #4 of group/project is not in iteration gid://gitlab/Iteration/9 after the assignment"}},
		{name: "epic", want: []string{`creating epic "roadmap" in group e2e-group: `, "Epics are not available"}},
		{name: "epic note", want: []string{"writing a note on epic &5 of e2e-group: ", "Noteable not found"}},
		{name: "epic note refused", want: []string{"GitLab refused the note on epic &5: Note is too long"}},
		{name: "epic note no thread", want: []string{"for epic &5, want a note and its discussion"}},
		{name: "epic note id", want: []string{`reading the note id out of "gid://gitlab/Note/"`}},
		{name: "epic child read", want: []string{"reading issue #4 of group/project as a work item: "}},
		{name: "epic child", want: []string{"assigning issue #4 of group/project to epic &5: ", "Hierarchy is invalid"}},
		{name: "epic child refused", want: []string{"GitLab refused to assign issue #4 to epic &5: Already a child"}},
		{name: "issue", want: []string{"creating an issue in project 2: ", "403"}},
		{name: "label", want: []string{`creating label "triage-`, "in project 2: ", "403"}},
		{name: "milestone", want: []string{`creating milestone "sprint-`, "in project 2: ", "403"}},
		{name: "job token scope", want: []string{"allowing project 3 on the job token allowlist of project 2: ", "403"}},
		{name: "merge trains", want: []string{"enabling merge trains on project 2: ", "404"}},
		{name: "author approval", want: []string{"allowing author approval on project 2: ", "403"}},
		{name: "mergeable approvals", want: []string{"clearing the approvals of merge request !2 in project 1: ", "422"}},
		{name: "merge train switches", want: []string{"GitLab did not keep merge trains enabled on mergetrain-run/mergetrain"}},
		{name: "project mirror", want: []string{"creating a mirror of project 13: ", "403"}},
		{name: "alert integration", want: []string{"creating the HTTP alert integration on group/proj: ", "Project not found"}},
		{name: "alert refused", want: []string{"httpIntegrationCreate answered errors: [Limit reached]"}},
		{name: "alert no address", want: []string{"httpIntegrationCreate answered no URL or token"}},
		{name: "alert notify refused", want: []string{"the alert notify answered HTTP 422"}},
		{name: "alert notify no alert", want: []string{"reading the created alert IID: expected exactly one alert with an IID, got 0"}},
		{name: "alert notify unreached", want: []string{"firing the alert at http://127.0.0.1:"}},
		{name: "commit file", want: []string{`committing README.md on "feature" in project 2: `, "403"}},
		{name: "commit file read", want: []string{`reading the existing README.md on "feature" in project 2: `, "403"}},
		{name: "commit file update", want: []string{`updating README.md on "feature" in project 2: `, "403"}},
		{name: "branch", want: []string{`creating branch "feature" from "trunk" in project 2: `, "403"}},
		{name: "fine-grained token", want: []string{"minting a fine-grained token for user 21: ", "403"}},
		{name: "shared world", want: []string{errWorldAborted.Error(), "(built by TestBuilderFatalCase_NamedByTheParent_RunsInAChildProcess/first_ask)"}},
		{name: "terraform push token", want: []string{SettingGitLabToken + " is required to reach the Terraform state backend"}},
		{name: "terraform lock token", want: []string{SettingGitLabToken + " is required to reach the Terraform state backend"}},
		{name: "terraform push refused", want: []string{"pushing Terraform state serial 1: HTTP 422"}},
		{name: "terraform lock refused", want: []string{`locking Terraform state "e2e-state" of project 2: HTTP 403`}},
		{name: "terraform unlock refused", want: []string{`unlocking Terraform state "e2e-state" of project 2: HTTP 409`}},
		{name: "rest probe", want: []string{"probing GET projects/2: no answer: "}},
		{name: "graphql probe", want: []string{"the GraphQL probe failed: "}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			out := runBuilderFatalCase(t, testCase.name)
			for _, want := range testCase.want {
				if !strings.Contains(out, want) {
					t.Errorf("the child printed:\n%s\nwant it to say %q", out, want)
				}
			}
		})
	}
	if len(cases) != len(builderFatalCases) {
		t.Errorf("%d cases are checked of the %d a child can run", len(cases), len(builderFatalCases))
	}
}
