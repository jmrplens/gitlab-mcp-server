// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// mergerequests_extras_test.go covers what else hangs off a merge request
// through the server: the context commits it pins, the to-do it raises for
// the caller, the issues its description closes, and the pipeline it runs
// or that its configuration refuses. Everything here is shared across the
// surfaces, because none of it consumes the request: a pinned commit is
// unpinned again, a to-do is resolved before the next surface raises its
// own, a pipeline may be created twice.

package common

import (
	"fmt"
	"slices"
	"testing"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mergerequests"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/mrcontextcommits"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/pipelines"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The related issues wait. GitLab derives the related issues from the
// request's title, description, notes and commits when the list is read, so
// the first poll answers; the poll stays as a guard, with the budget the old
// suite gave it.
const (
	relatedIssuesInterval = 2 * time.Second
	relatedIssuesWait     = 120 * time.Second
)

// The wait for GitLab to resolve a surface's to-do after the description
// edit. The resolution is a Sidekiq job, so the budget is one a loaded
// instance meets, and the interval is short because the job usually runs
// within a second of the edit.
const (
	todoResolvedInterval = 500 * time.Millisecond
	todoResolvedWait     = 90 * time.Second
)

// mrPipelineCIYAML runs one job for merge request pipelines only, so that
// creating a pipeline for the request produces one and pushing to the
// branch does not. The job may stay pending without a runner; the pipeline
// is what the scenario reads.
const mrPipelineCIYAML = `mr-check:
  script:
    - echo ok
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
`

// mrRefusedCIYAML admits every pipeline but a merge request's, so that
// creating one for the request is refused by the workflow rules rather than
// by a missing configuration, which an instance with Auto DevOps on would
// fill in.
const mrRefusedCIYAML = `workflow:
  rules:
    - if: $CI_PIPELINE_SOURCE == "merge_request_event"
      when: never
    - when: always

noop:
  script:
    - echo ok
`

// mrExtrasFixture is a request with an issue for its description to close
// and two commits the request's diff does not carry.
type mrExtrasFixture struct {
	// mr is the request the context commits, the to-do and the related
	// issues are read on.
	mr mergeRequestFixture
	// issue is the one the request's description closes.
	issue fixture.Issue
	// context is a commit on a branch unrelated to mr's, which is what the
	// context commits API pins: a commit the repository has and the diff
	// does not.
	context fixture.Commit
	// second is another commit of the same branch. Both are unpinned in one
	// call, which removed only the last one while the list was sent as a
	// repeated bare key.
	second fixture.Commit
}

// buildMRExtrasFixture creates the project, the issue, the request and the
// two unrelated commits.
func buildMRExtrasFixture(e *harness.Env) mrExtrasFixture {
	e.T.Helper()

	mr := newMergeRequestFixture(e, "mrextras")
	issue := fixture.NewIssue(e, mr.project, "closed by the merge request")
	contextBranch := fixture.NewBranch(e, mr.project, e.Name("context"))
	context := fixture.CommitFile(e, mr.project, contextBranch.Name, "context.txt", "context payload\n", "context commit for the merge request")
	second := fixture.CommitFile(e, mr.project, contextBranch.Name, "context-second.txt", "second payload\n", "second context commit for the merge request")
	return mrExtrasFixture{mr: mr, issue: issue, context: context, second: second}
}

// contextCommitIDs lists the SHAs of the context commits an answer carries.
func contextCommitIDs(commits []mrcontextcommits.CommitItem) []string {
	ids := make([]string, 0, len(commits))
	for _, commit := range commits {
		ids = append(ids, commit.ID)
	}
	return ids
}

// contextCommitBySHA finds one of the context commits an answer carries by
// its SHA.
func contextCommitBySHA(commits []mrcontextcommits.CommitItem, sha string) (mrcontextcommits.CommitItem, bool) {
	for _, commit := range commits {
		if commit.ID == sha {
			return commit, true
		}
	}
	return mrcontextcommits.CommitItem{}, false
}

// assertCommitWithLinkKeys holds the two context commit routes to the
// entities their handlers present, as GitLab's source reads: the list presents CommitWithLink, so the commit the
// token's own user authored carries that user as its author and a rendered
// title, and the create answer presents Commit and carries neither.
func assertCommitWithLinkKeys(e *harness.Env, pinned mrcontextcommits.CreateOutput, listed mrcontextcommits.ListOutput, sha string) {
	e.T.Helper()

	if created, ok := contextCommitBySHA(pinned.Commits, sha); ok && (created.Author != nil || created.TitleHTML != "") {
		e.T.Errorf("context_commits_create answered %s with the list's keys (author %+v, title_html %q), want the Commit entity alone",
			sha, created.Author, created.TitleHTML)
	}
	row, ok := contextCommitBySHA(listed.Commits, sha)
	if !ok {
		return
	}
	if row.Author == nil || row.Author.Username != e.Runtime().Username {
		e.T.Errorf("the listed context commit %s carries the author %+v, want the run's own %s", sha, row.Author, e.Runtime().Username)
	}
	if row.TitleHTML == "" {
		e.T.Errorf("the listed context commit %s carries no title_html, which CommitWithLink renders under type: :full", sha)
	}
}

// TestMergeRequestExtras_ContextCommitsTodoAndRelatedIssues drives, on
// every surface and one shared request, the three things that hang off it
// without consuming it: two unrelated commits are pinned as context, found in
// the listing, one of them held to its author's account and its rendered
// title, which the pin's own answer does not carry, and unpinned in one call
// that has to remove both; a to-do is raised for the
// caller and a second one is refused as already pending; and the description
// is rewritten to a closing reference, after which the issue it names is
// waited for among the related issues and the to-do for GitLab to resolve
// it.
//
// The last wait is what keeps the surfaces apart. Editing the description
// makes GitLab mark the caller's pending to-dos on the request done, in a
// Sidekiq job that resolves whatever is pending when it runs rather than
// what was pending when it was queued. Run late, one surface's job can take
// the to-do the next surface has just raised, which is then never listed, or
// let a second create_todo through where its refusal is expected. Each
// surface therefore writes a description of its own, so that each edit
// queues the job, and waits for that job before the next surface starts.
//
// Replaces: TestIndividual_MRExtras
func TestMergeRequestExtras_ContextCommitsTodoAndRelatedIssues(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildMRExtrasFixture, func(e *harness.Env, surface harness.Surface, f mrExtrasFixture) {
		s := e.On(surface)
		params := f.mr.params()

		commits := withParams(params, map[string]any{"commits": []string{f.context.SHA, f.second.SHA}})
		pinned := harness.Do[mrcontextcommits.CreateOutput](s, actionMergeRequestContextCommitsCreate, commits)
		if !slices.Contains(contextCommitIDs(pinned.Commits), f.context.SHA) {
			e.T.Fatalf("context_commits_create answered %v, want the pinned commit %s", contextCommitIDs(pinned.Commits), f.context.ShortID)
		}
		listed := harness.Do[mrcontextcommits.ListOutput](s, actionMergeRequestContextCommitsList, params)
		if ids := contextCommitIDs(listed.Commits); !slices.Contains(ids, f.context.SHA) || !slices.Contains(ids, f.second.SHA) {
			e.T.Errorf("the request's context commits do not hold %s and %s: %v", f.context.ShortID, f.second.ShortID, ids)
		}
		assertCommitWithLinkKeys(e, pinned, listed, f.context.SHA)
		harness.DoVoid(s, actionMergeRequestContextCommitsDelete, commits)
		remaining := harness.Do[mrcontextcommits.ListOutput](s, actionMergeRequestContextCommitsList, params)
		if len(remaining.Commits) != 0 {
			e.T.Errorf("the request still lists %d context commit(s) after the unpin: %v", len(remaining.Commits), contextCommitIDs(remaining.Commits))
		}

		todo := harness.Do[mergerequests.CreateTodoOutput](s, actionMergeRequestCreateTodo, params)
		if todo.ID == 0 || todo.State != "pending" {
			e.T.Fatalf("create_todo answered %+v, want a pending to-do with an ID", todo)
		}
		// The to-do is settled on every way out of the surface, the
		// passing one included: after the description edit settleTodo waits
		// for GitLab to resolve it, and before the edit it marks it done.
		edited := false
		defer func() { settleTodo(e, f.mr.project.ID, todo.ID, edited) }()
		assertTodoPending(e, f.mr.project.ID, todo.ID)
		refusal := harness.ExpectToolError(s, actionMergeRequestCreateTodo, params, "already exists")
		assertMentions(e, "the refusal of a second to-do", refusal, "user.todo_list")

		f.mr.awaitPrepared(e, s)
		description := fmt.Sprintf("Closes #%d (edited on the %s surface)", f.issue.IID, surface)
		updated := harness.Do[mergerequests.Output](s, actionMergeRequestUpdate, withParams(params, map[string]any{"description": description}))
		edited = true
		if updated.IID != f.mr.mr.IID || updated.Description != description {
			e.T.Fatalf("merge_request update answered %+v, want request !%d describing %q", updated, f.mr.mr.IID, description)
		}
		related := harness.Eventually(s, actionMergeRequestRelatedIssues, params, relatedIssuesInterval, relatedIssuesWait,
			func(out mergerequests.RelatedIssuesOutput) bool { return relatedIssueListed(out, f.issue.IID) })
		e.T.Logf("issue #%d is among the %d related issue(s)", f.issue.IID, len(related.Issues))
	})
}

// TestMergeRequestContextCommits_List_PagesOneCommitAtATime pins two
// commits of an unrelated branch to one merge request and pages through
// them one at a time on every surface. GitLab pages the context commits
// although the route declares neither page nor per_page, and the action used
// to read the first twenty and head its Markdown as though they were all.
//
// The two are pinned through client-go while the fixture is built, since the
// scenario is the listing's and neither commit carries a trailer, which is the
// one thing client-go cannot decode on that route.
func TestMergeRequestContextCommits_List_PagesOneCommitAtATime(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) mergeRequestFixture {
		f := newMergeRequestFixture(e, "mrcontextpage")
		branch := fixture.NewBranch(e, f.project, e.Name("context"))
		first := fixture.CommitFile(e, f.project, branch.Name, "context-a.txt", "first context payload\n", "first context commit")
		second := fixture.CommitFile(e, f.project, branch.Name, "context-b.txt", "second context payload\n", "second context commit")
		if _, _, err := e.Client().GL().MergeRequestContextCommits.CreateMergeRequestContextCommits(f.project.ID, f.mr.IID,
			&gl.CreateMergeRequestContextCommitsOptions{Commits: &[]string{first.SHA, second.SHA}}, gl.WithContext(e.Ctx)); err != nil {
			e.T.Fatalf("pinning %s and %s to request !%d: %v", first.ShortID, second.ShortID, f.mr.IID, err)
		}
		return f
	}, func(e *harness.Env, surface harness.Surface, f mergeRequestFixture) {
		assertPagesOneAtATime(e, e.On(surface), actionMergeRequestContextCommitsList, f.params(),
			func(out mrcontextcommits.ListOutput) ([]string, toolutil.PaginationOutput) {
				return contextCommitIDs(out.Commits), out.Pagination
			})
	})
}

// projectTodos lists the caller's to-dos of one project in one state through
// client-go rather than the server, because only what the server dispatched
// is credited as coverage and a precondition read is not a scenario. The
// project narrows the list to the to-dos this scenario raised, so a page of
// other ones cannot hide the one looked for.
func projectTodos(e *harness.Env, projectID int64, state string) ([]*gl.Todo, error) {
	todos, _, err := e.Client().GL().Todos.ListTodos(&gl.ListTodosOptions{
		ProjectID: new(projectID),
		State:     new(state),
	}, gl.WithContext(e.Ctx))
	return todos, err
}

// holdsTodo reports whether a to-do listing holds the one with the given ID.
func holdsTodo(todos []*gl.Todo, todoID int64) bool {
	return slices.ContainsFunc(todos, func(todo *gl.Todo) bool { return todo.ID == todoID })
}

// assertTodoPending reads the caller's pending to-dos of the project once and
// stops the surface unless the one create_todo answered is among them, which
// is the state that makes GitLab refuse a second to-do for the same request.
//
// One read is enough and a wait would only put the failure off: GitLab
// writes the to-do in the request create_todo is answered by and lists it
// from the same table, so a to-do missing here has already been resolved,
// and a resolved to-do does not become pending again. What resolves it is a
// job GitLab runs in the background for the caller on the request: the one a
// description edit queues, which the scenario waits out on every surface, or
// the refresh that a push to the source branch runs. The message names them,
// so that a failure points at a job rather than at a slow list, and the
// refusal assertion after it is not left to fail on a created to-do.
func assertTodoPending(e *harness.Env, projectID, todoID int64) {
	e.T.Helper()
	pending, err := projectTodos(e, projectID, todoStatePending)
	if err != nil {
		e.T.Fatalf("listing the pending to-dos of project %d: %v", projectID, err)
	}
	if !holdsTodo(pending, todoID) {
		e.T.Fatalf("to-do %d is not among the %d pending to-do(s) of project %d although create_todo answered it pending: "+
			"a background job resolved it, which GitLab runs for the caller on a request after a description edit or a push to its source branch",
			todoID, len(pending), projectID)
	}
}

// settleTodo leaves nothing of a surface's to-do for the next surface to
// meet, on every way out of the surface, which is why the scenario defers it.
// Once GitLab has answered the description edit, the job the edit queued may
// still be waiting to run, and marking the to-do done would not stop that job
// from resolving the to-do the next surface raises, so after the edit
// settleTodo waits for the job to resolve this one. Before the edit, or when
// the job has not run within the wait, it marks the to-do done, because a
// to-do left pending would make the next surface's create answer the refusal
// where it expects the to-do; a wait that runs out is reported with Errorf,
// since a Fatalf would stop the deferred call before the mark.
func settleTodo(e *harness.Env, projectID, todoID int64, edited bool) {
	e.T.Helper()
	if edited {
		err := awaitTodoResolved(e, projectID, todoID)
		if err == nil {
			return
		}
		e.T.Errorf("waiting for GitLab to resolve to-do %d after the description edit: %v", todoID, err)
	}
	markTodoDone(e, todoID)
}

// awaitTodoResolved waits until GitLab has marked a surface's to-do done,
// which it does in a Sidekiq job for the caller's pending to-dos on a request
// whose description the caller edited. Seeing the surface's own to-do done is
// the one observation that the job has run, so once this returns nil the job
// can no longer resolve the to-do the next surface raises on the same
// request.
func awaitTodoResolved(e *harness.Env, projectID, todoID int64) error {
	return harness.Poll(e.Ctx, todoResolvedInterval, todoResolvedWait, func() (bool, string, error) {
		done, listErr := projectTodos(e, projectID, todoStateDone)
		if listErr != nil {
			return harness.WaitThrough("listing the done to-dos", listErr)
		}
		if holdsTodo(done, todoID) {
			return true, "", nil
		}
		return false, fmt.Sprintf("to-do %d is not among the %d done to-do(s) of project %d yet", todoID, len(done), projectID), nil
	})
}

// markTodoDone marks a to-do done through client-go, failing the test when
// GitLab refuses.
func markTodoDone(e *harness.Env, todoID int64) {
	e.T.Helper()
	if _, err := e.Client().GL().Todos.MarkTodoAsDone(todoID, gl.WithContext(e.Ctx)); err != nil {
		e.T.Errorf("marking to-do %d done: %v", todoID, err)
	}
}

// pipelineListed reports whether a request's pipelines hold the one with
// the given ID.
func pipelineListed(out mergerequests.PipelinesOutput, id int64) bool {
	for _, pipeline := range out.Pipelines {
		if pipeline.ID == id {
			return true
		}
	}
	return false
}

// relatedIssueListed reports whether a related issues listing holds the
// issue.
func relatedIssueListed(out mergerequests.RelatedIssuesOutput, iid int64) bool {
	for _, issue := range out.Issues {
		if issue.IID == iid {
			return true
		}
	}
	return false
}

// mrPipelineFixture is two requests in one project: one whose branch runs a
// job on merge request pipelines, one whose branch's workflow rules admit
// no merge request pipeline at all.
type mrPipelineFixture struct {
	admitted mergeRequestFixture
	refused  mergeRequestFixture
}

// buildMRPipelineFixture creates the project and the two requests, each
// from a branch carrying its own CI configuration. The file lands on the
// branch before the request exists, so the request is born with a visible
// configuration rather than racing GitLab's refresh of its merge ref.
func buildMRPipelineFixture(e *harness.Env) mrPipelineFixture {
	e.T.Helper()

	project := fixture.NewProject(e, fixture.WithNamePrefix("mrpipeline"))
	return mrPipelineFixture{
		admitted: newMergeRequestWithCI(e, project, "admitted", mrPipelineCIYAML),
		refused:  newMergeRequestWithCI(e, project, "refused", mrRefusedCIYAML),
	}
}

// newMergeRequestWithCI opens a request from a branch carrying the given CI
// configuration.
//
// Its commit carries no skip marker, unlike the configurations the other
// scenarios commit, and must not, for each of its three callers. It lands on
// a feature branch rather than the default one, and the admitted
// configuration's push starts nothing, since its one job runs only on merge
// request events. The request's pipeline is created by
// MergeRequests::CreatePipelineService, which does not pass ignore_skip_ci as
// the pipelines API does, and GitLab judges the marker before the workflow
// rules: a marked head would answer the admitted case with a skipped
// pipeline, and the refused case with one too, instead of the workflow rules'
// 400. The refused configuration's push does run its noop job, which nothing
// reads or waits for. The auto-merge scenario waits for the push's own
// pipeline, which its configuration keeps pending, to be the request's head
// pipeline before it arms the merge, and a marked push would record that
// pipeline skipped, a finished status, so the request would have no
// unfinished pipeline to arm the merge against.
func newMergeRequestWithCI(e *harness.Env, project fixture.Project, prefix, ciYAML string) mergeRequestFixture {
	e.T.Helper()

	branch := fixture.NewBranch(e, project, e.Name(prefix))
	//gitlab:allow-push-pipeline a merge request pipeline honors the marker, and auto-merge arms against the push's pipeline
	commit := fixture.CommitFile(e, project, branch.Name, fixture.CIFilePath, ciYAML, "ci: the "+prefix+" configuration")
	mr := fixture.NewMergeRequest(e, project, branch.Name, project.DefaultBranch, e.Name(prefix))
	return mergeRequestFixture{project: project, branch: branch, commit: commit, mr: mr}
}

// TestMergeRequestPipeline_Create_RunsOrIsRefusedByTheRules creates a
// pipeline on every surface for the request whose branch runs a job on
// merge request pipelines, reads the pipeline off the answer and finds it
// again in the request's own pipelines listing, asks for a second one in the
// background and waits for the listing to grow, then asks for one on the
// request whose workflow rules admit none and reads the refusal, which
// names the configuration file a caller should look at and carries
// GitLab's own reason.
//
// Replaces: TestIndividual_MRExtras
func TestMergeRequestPipeline_Create_RunsOrIsRefusedByTheRules(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, buildMRPipelineFixture, func(e *harness.Env, surface harness.Surface, f mrPipelineFixture) {
		s := e.On(surface)

		// GitLab answers 405 while the request's diff is still being written,
		// which the fixture's readiness wait covers on a quiet instance and
		// a loaded one may outlast; the old suite met that same answer and
		// retried for two minutes.
		created := harness.Eventually(s, actionMergeRequestCreatePipeline, f.admitted.params(), mergeRequestReadInterval, mergeRequestReadWait,
			func(out pipelines.Output) bool { return out.ID != 0 })
		if created.Source != "merge_request_event" {
			e.T.Errorf("create_pipeline answered %+v, want a merge request pipeline", created)
		}
		// The listing is asked here rather than beside the approval
		// scenario, which runs on a branch whose pipeline count depends on
		// whether the instance has Auto DevOps on: this request has a
		// pipeline of its own that was just created, so the listing can be
		// held to it.
		listed := harness.Eventually(s, actionMergeRequestPipelines, f.admitted.params(), mergeRequestReadInterval, mergeRequestReadWait,
			func(out mergerequests.PipelinesOutput) bool { return pipelineListed(out, created.ID) })
		e.T.Logf("the request lists %d pipeline(s), the created one among them", len(listed.Pipelines))

		// The same creation asked for in the background is answered before
		// the pipeline exists, so the listing is where it turns up.
		queued := harness.Do[mergerequests.CreatePipelineOutput](s, actionMergeRequestCreatePipeline, withParams(f.admitted.params(), map[string]any{"async": true}))
		if !queued.CreationQueued || queued.ID != 0 {
			e.T.Errorf("create_pipeline with async answered %+v, want the creation queued and no pipeline", queued)
		}
		grown := harness.Eventually(s, actionMergeRequestPipelines, f.admitted.params(), mergeRequestReadInterval, mergeRequestReadWait,
			func(out mergerequests.PipelinesOutput) bool { return len(out.Pipelines) > len(listed.Pipelines) })
		e.T.Logf("the request lists %d pipeline(s) once the background creation is done", len(grown.Pipelines))

		// Two halves of one message: GitLab's own reason, which names the
		// keyword whose rules filtered the pipeline out, and this server's
		// hint for a 400, which names the file a caller should look at.
		refusal := harness.ExpectToolError(s, actionMergeRequestCreatePipeline, f.refused.params(), ".gitlab-ci.yml")
		assertMentions(e, "the refusal of a pipeline no rule admits", refusal, "workflow:rules", "did not run")
	})
}
