// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// project.go builds the project most tests start from, and knows how to make
// one disappear for good.
//
// Deleting is the harder half. GitLab keeps a deleted project around for a
// retention period and renames its path while it waits, so a test that
// deleted its project and a sweep that found it later have to do the same
// two-step dance: mark, re-read the path GitLab gave it, then remove it
// permanently under that path. The dance lives here once and every deletion
// in the package goes through it.

package fixture

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// DefaultBranch is the branch every project this package creates is
// initialized with. It is spelled once so that a test naming a ref and a
// builder creating one agree.
const DefaultBranch = "main"

// Project is a project a builder created, as a test refers to it.
type Project struct {
	// ID is the numeric identifier every project-scoped action takes.
	ID int64
	// Path is the full path with its namespace, such as e2e-user/name.
	Path string
	// Name is the project's display name.
	Name string
	// DefaultBranch is the branch the repository was initialized with.
	DefaultBranch string
	// HTTPURLToRepo is the clone URL GitLab published for it, which is what
	// a mirror needs when no internal address is configured.
	HTTPURLToRepo string
	// NamespaceID is the namespace it was created in: the group's when a
	// group was named, the user's otherwise.
	NamespaceID int64
}

// IDParam spells the project's ID as the project_id parameter takes it.
//
// Every action's project_id is declared a string, because the parameter also
// accepts a path. The two dispatcher surfaces coerce a number into that
// string before they validate; the individual surface validates what it was
// sent against the schema and refuses a number. A test that sends the same
// call to all three therefore spells the ID the way the schema declares it.
func (p Project) IDParam() string {
	return strconv.FormatInt(p.ID, 10)
}

// projectSpec is what a builder asks GitLab for.
type projectSpec struct {
	name        string
	description string
	visibility  gl.VisibilityValue
	readme      bool
	namespaceID int64
	// ownerID is the user whose personal namespace the project is created in,
	// through the administrator route that creates one for another user.
	ownerID int64
}

// ProjectOption adjusts one project builder.
type ProjectOption func(*projectSpec)

// InGroup creates the project under the given group rather than under the
// authenticated user's own namespace. Iterations, epics and group-level
// policies need a project with a group parent.
func InGroup(group Group) ProjectOption {
	return func(spec *projectSpec) { spec.namespaceID = group.ID }
}

// OwnedBy creates the project in the user's personal namespace rather than in
// the run user's, through the administrator route that creates a project for
// another user. A fine-grained grant at the personal-projects level covers
// exactly the projects of its user's own namespace, so a scenario about one
// needs a project there.
func OwnedBy(user User) ProjectOption {
	return func(spec *projectSpec) { spec.ownerID = user.ID }
}

// WithVisibility sets the project's visibility. Private is the default,
// because a public project on a shared instance is visible to everyone else
// running tests there.
func WithVisibility(visibility gl.VisibilityValue) ProjectOption {
	return func(spec *projectSpec) { spec.visibility = visibility }
}

// WithoutReadme creates an empty repository with no default branch. A test of
// the very first commit, or of an import into an empty project, needs one.
func WithoutReadme() ProjectOption {
	return func(spec *projectSpec) { spec.readme = false }
}

// WithNamePrefix changes the prefix the project's generated name opens with.
// The run ID and the test's own name follow it either way.
func WithNamePrefix(prefix string) ProjectOption {
	return func(spec *projectSpec) { spec.name = prefix }
}

// NewProject creates a private project initialized with a README on
// DefaultBranch, waits until that branch is readable, and registers its
// permanent deletion on the Env.
//
// The name carries the run ID and the test's name, so a sweep can tell whose
// it is; the creation is retried on the failures CreateRetryable names.
func NewProject(e *harness.Env, opts ...ProjectOption) Project {
	e.T.Helper()
	armSweep(e)

	spec := projectSpec{name: "proj", description: "e2e: " + e.T.Name(), visibility: gl.PrivateVisibility, readme: true}
	for _, opt := range opts {
		opt(&spec)
	}

	project, err := createProject(e, spec, func() string { return e.Name(spec.name) })
	if err != nil {
		e.T.Fatalf("creating the project fixture: %v", err)
	}
	e.Defer("project "+project.Path, func(ctx context.Context) error {
		return DeleteProject(ctx, e.Client(), project.ID, project.Path)
	})

	if spec.readme {
		waitForDefaultBranch(e, project)
	}
	return project
}

// createProject asks GitLab for a project under a fresh name on every
// attempt, since a name refused as taken must not be offered again.
func createProject(e *harness.Env, spec projectSpec, nextName func() string) (Project, error) {
	e.T.Helper()

	enterprise := e.Runtime().Tier.IsEnterprise()
	return retryWhen(e, "create project", createRetries,
		func(err error) bool { return CreateRetryable(err, enterprise) },
		func() (Project, error) {
			name := nextName()
			opts := &gl.CreateProjectOptions{
				Name:                 new(name),
				Description:          new(spec.description),
				Visibility:           new(spec.visibility),
				InitializeWithReadme: new(spec.readme),
			}
			if spec.readme {
				opts.DefaultBranch = new(DefaultBranch)
			}
			if spec.namespaceID != 0 {
				opts.NamespaceID = new(spec.namespaceID)
			}
			var created *gl.Project
			var err error
			if spec.ownerID != 0 {
				forUser := gl.CreateProjectForUserOptions(*opts)
				created, _, err = e.Client().GL().Projects.CreateProjectForUser(spec.ownerID, &forUser, gl.WithContext(e.Ctx))
			} else {
				created, _, err = e.Client().GL().Projects.CreateProject(opts, gl.WithContext(e.Ctx))
			}
			if err != nil {
				return Project{}, err
			}
			return projectOf(created), nil
		})
}

// projectOf reads what a test needs out of what GitLab returned.
func projectOf(p *gl.Project) Project {
	project := Project{
		ID:            p.ID,
		Path:          p.PathWithNamespace,
		Name:          p.Name,
		DefaultBranch: p.DefaultBranch,
		HTTPURLToRepo: p.HTTPURLToRepo,
	}
	if p.Namespace != nil {
		project.NamespaceID = p.Namespace.ID
	}
	return project
}

// waitForDefaultBranch holds the test until the project's default branch is
// readable, writing it from a commit when the background README job has not
// produced it in time, and failing the test only when the branch stays
// unreadable afterwards or the read itself fails.
//
// GitLab initializes the README in a background job, so the project exists
// before its branch does. Under parallel load (around sixty projects at once)
// that job can take well over thirty seconds, so the budget is long and the
// Sidekiq queue is drained first, since the branch cannot appear before the
// job that writes it has run.
func waitForDefaultBranch(e *harness.Env, project Project) {
	e.T.Helper()

	DrainSidekiq(e.Ctx, e.Client())
	ensureDefaultBranch(e, project, budget(e, branchWait, enterpriseBranchWait))
}

// ensureDefaultBranch holds the test until the project's default branch is
// readable, waiting wait for the background README job and, when it does not
// appear in time, recording why and writing the branch from a commit.
//
// The README job runs asynchronously, so under the load of a release run
// (scores of projects created at once) it can still be queued when the wait
// ends, leaving the branch every later step needs missing although nothing is
// wrong (#1901). Rather than fail on a bare 404, the wait says what state the
// repository and the Sidekiq backlog were in, then creates the branch itself,
// which an empty repository takes and a README job landing afterwards is a
// no-op against, so the project is usable whether or not that job ever ran.
//
// Only a spent budget triggers that recovery: a wait that ends on any other
// error is the read itself failing (a 403, a cancelled context), which no
// commit would cure, so it fails the test with its cause rather than mutating
// the project behind a "not ready after ..." message that would misreport it.
func ensureDefaultBranch(e *harness.Env, project Project, wait time.Duration) {
	e.T.Helper()

	err := waitForBranch(e.Ctx, e.Client(), project.ID, project.DefaultBranch, wait)
	if err == nil {
		return
	}
	if !errors.Is(err, harness.ErrPollTimeout) {
		e.T.Fatalf("waiting for default branch %q of project %d: %v", project.DefaultBranch, project.ID, err)
	}
	e.T.Logf("default branch %q of project %d not ready after %s (%s); creating it from a commit",
		project.DefaultBranch, project.ID, wait, defaultBranchState(e.Ctx, e.Client(), project.ID))
	createDefaultBranch(e, project, wait)
}

// createDefaultBranch writes the project's default branch from a commit and
// holds the test until it is readable.
//
// The commit and the background README job race: either can write the branch,
// and either can make the other's write fail (an "already exists" refusal when
// the job wrote the first file first, a ref-update conflict when both reached
// the ref at once). A commit error is therefore not a failure on its own; what
// decides is whether the branch became readable. So the branch is re-read
// whatever the commit answered, and only one still missing after that fails
// the test. The commit error, when there was one, is the likeliest cause of a
// branch that never appeared and is reported alongside the wait that gave up.
func createDefaultBranch(e *harness.Env, project Project, wait time.Duration) {
	e.T.Helper()

	_, _, commitErr := e.Client().GL().Commits.CreateCommit(project.ID, &gl.CreateCommitOptions{
		Branch:        new(project.DefaultBranch),
		CommitMessage: new("Initialize repository"),
		Actions: []*gl.CommitActionOptions{{
			Action:   new(gl.FileCreate),
			FilePath: new("README.md"),
			Content:  new("# " + project.Name + "\n"),
		}},
	}, gl.WithContext(e.Ctx))
	waitErr := waitForBranch(e.Ctx, e.Client(), project.ID, project.DefaultBranch, wait)
	if waitErr == nil {
		return
	}
	if commitErr != nil {
		e.T.Fatalf("creating the default branch %q of project %d from a commit: %v (branch still unreadable: %v)",
			project.DefaultBranch, project.ID, commitErr, waitErr)
	}
	e.T.Fatalf("waiting for branch %q of project %d after creating it from a commit: %v", project.DefaultBranch, project.ID, waitErr)
}

// defaultBranchState describes why the default branch might still be missing:
// the project's repository state and the Sidekiq backlog, so a failure says
// more than "HTTP 404" (#1901). It is best effort, and a read that fails is
// reported in place rather than hidden.
func defaultBranchState(ctx context.Context, client *gitlabclient.Client, projectID int64) string {
	var repo string
	if project, _, err := client.GL().Projects.GetProject(projectID, nil, gl.WithContext(ctx)); err == nil {
		repo = fmt.Sprintf("import_status=%q empty_repo=%t default_branch=%q", project.ImportStatus, project.EmptyRepo, project.DefaultBranch)
	} else {
		repo = "project unreadable: " + err.Error()
	}
	queue := "sidekiq unreadable"
	if stats, _, err := client.GL().Sidekiq.GetJobStats(gl.WithContext(ctx)); err == nil && stats != nil {
		queue = fmt.Sprintf("sidekiq_enqueued=%d", stats.Jobs.Enqueued)
	}
	return repo + " " + queue
}

// The waits a branch may take to become readable.
const (
	branchWait           = 90 * time.Second
	enterpriseBranchWait = 240 * time.Second
	branchPollInterval   = 500 * time.Millisecond
)

// waitForBranch polls until the branch is readable or the budget is spent. A
// 404, a 429 and every 5xx keep it polling, because each is what GitLab
// answers while it converges; any other answer is a failure of its own.
//
// A read still in flight when the budget expires is the budget expiring all
// the same, not a failure of its own: the poll context cancels the request
// before Poll's own timer fires, so the read comes back with that context's
// DeadlineExceeded and Poll hands it on as a read error instead of a timeout.
// When it was this wait's own budget that ran out (the poll context is done
// while the caller's context is still alive), that is reported as
// [harness.ErrPollTimeout] so the caller recovers as it does for a timer-driven
// timeout. A DeadlineExceeded the caller's own context carried in, a
// cancellation, and a DeadlineExceeded from anything other than this budget (a
// per-request client timeout, say, while the budget is still alive) all pass
// through unchanged, because none is this wait's budget to recover from.
func waitForBranch(ctx context.Context, client *gitlabclient.Client, projectID int64, branch string, wait time.Duration) error {
	pollCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	err := harness.Poll(pollCtx, branchPollInterval, wait, func() (bool, string, error) {
		_, resp, err := client.GL().Branches.GetBranch(projectID, branch, gl.WithContext(pollCtx))
		if err == nil {
			return true, fmt.Sprintf("branch %q readable in project %d", branch, projectID), nil
		}
		state := fmt.Sprintf("branch %q in project %d: %v", branch, projectID, err)
		if resp != nil {
			state = fmt.Sprintf("branch %q in project %d: HTTP %d", branch, projectID, resp.StatusCode)
		}
		if resp == nil && !IsTransientNetwork(err) {
			return false, state, fmt.Errorf("reading branch %q of project %d: %w", branch, projectID, err)
		}
		if resp != nil && !convergingStatus(resp.StatusCode) {
			return false, state, fmt.Errorf("reading branch %q of project %d: %w", branch, projectID, err)
		}
		return false, state, nil
	})
	if err != nil && ctx.Err() == nil && pollCtx.Err() != nil && errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w after %s (last state: %w)", harness.ErrPollTimeout, wait, err)
	}
	return err
}

// convergingStatus reports whether an HTTP status is one GitLab answers while
// an object it has just been told about is still being written.
func convergingStatus(status int) bool {
	return status == http.StatusNotFound || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// DeleteProject removes a project permanently, whatever state it is in.
//
// It is two steps because GitLab CE with delayed deletion refuses a permanent
// removal of a project that is not yet marked for deletion, and renames the
// path of one that is (appending -deletion_scheduled-<ID>), so the second
// request has to name the path the first one produced. A project already
// marked, or already gone, is not an error: the point is that it ends up
// gone.
//
//nolint:dupl // DeleteGroup is this step for step on a service of its own, and the shared part is deletePermanently
func DeleteProject(ctx context.Context, client *gitlabclient.Client, projectID int64, path string) error {
	projects := client.GL().Projects
	return deletePermanently(ctx, "project", projectID, path, deletionSteps{
		mark: func(ctx context.Context) error {
			_, err := projects.DeleteProject(projectID, nil, gl.WithContext(ctx))
			return err
		},
		currentPath: func(ctx context.Context) (string, error) {
			current, _, err := projects.GetProject(projectID, nil, gl.WithContext(ctx))
			if err != nil {
				return "", err
			}
			return current.PathWithNamespace, nil
		},
		remove: func(ctx context.Context, path string) error {
			_, err := projects.DeleteProject(projectID, &gl.DeleteProjectOptions{
				PermanentlyRemove: new(true),
				FullPath:          new(path),
			}, gl.WithContext(ctx))
			return err
		},
	})
}

// deletionSteps are the three requests a permanent deletion is made of, for
// the one function that orders them.
type deletionSteps struct {
	// mark is the plain DELETE, which marks the object on an instance with
	// delayed deletion and removes it on one without.
	mark func(ctx context.Context) error
	// currentPath re-reads the object, whose path GitLab renamed when it
	// marked it.
	currentPath func(ctx context.Context) (string, error)
	// remove is the permanent DELETE under the path currentPath found.
	remove func(ctx context.Context, path string) error
}

// The wait a deletion gives a transfer still being applied to the object it
// deletes. An empty project or group moves in seconds, and the cleanup
// context around the whole deletion bounds it as well.
const (
	transitionWait         = 45 * time.Second
	transitionPollInterval = time.Second
)

// deletePermanently is the two-step dance both projects and groups go
// through, written once: mark, tolerating an object already marked; re-read
// the path; remove permanently under it. An object that is gone at any step
// is a success, because gone is what was asked for.
//
// GitLab 19.4 applies a transfer in the background, and an object a test
// moved can still be moving when its cleanup runs. Two refusals come from
// that. Marking an object whose transfer is under way is refused with 400
// "State cannot transition via ...", which [markForDeletion] waits through.
// A move that lands after the mark leaves the object unmarked, and the
// permanent removal is then refused with 400 "... must be marked for deletion
// first", which is answered by marking it and reading its path once more.
func deletePermanently(ctx context.Context, kind string, id int64, path string, steps deletionSteps) error {
	ctx, cancel := withCleanupTimeout(ctx)
	defer cancel()

	current, gone, err := markAndReread(ctx, kind, id, path, steps)
	if gone || err != nil {
		return err
	}
	path = current

	removeErr := steps.remove(ctx, path)
	if IsStatus(removeErr, http.StatusBadRequest) && toolutil.ContainsAny(removeErr, "must be marked for deletion first") {
		current, gone, err = markAndReread(ctx, kind, id, path, steps)
		if gone || err != nil {
			return err
		}
		path = current
		removeErr = steps.remove(ctx, path)
	}

	if removeErr != nil && !IsStatus(removeErr, http.StatusNotFound) {
		if IsStatus(removeErr, http.StatusBadRequest) && toolutil.ContainsAny(removeErr, "only available for subgroups") {
			// A top-level group on an instance with delayed deletion cannot be
			// permanently removed through the API, only marked; the mark step
			// above already scheduled it, which is as gone as the API allows
			// and is what the teardown asked for. A subgroup takes the
			// permanent removal, so this tolerance never hides a real failure
			// there. GitLab CE 18 with delayed deletion is where this bites,
			// on the World's own top-level group. The status is part of the
			// match: GitLab refuses this with 400, and the same words under
			// another status would be an answer this code has not seen.
			return nil
		}
		return fmt.Errorf("permanently deleting %s %d (%s): %w", kind, id, path, removeErr)
	}
	return nil
}

// markAndReread marks the object and reads back the path GitLab renamed it
// to, answering the path it knew when the read fails for another reason than
// the object being gone. gone reports that GitLab no longer has the object.
func markAndReread(ctx context.Context, kind string, id int64, path string, steps deletionSteps) (current string, gone bool, err error) {
	gone, err = markForDeletion(ctx, kind, id, path, steps)
	if gone || err != nil {
		return path, gone, err
	}
	read, readErr := steps.currentPath(ctx)
	switch {
	case readErr == nil:
		return read, false, nil
	case IsStatus(readErr, http.StatusNotFound):
		return path, true, nil
	default:
		return path, false, nil
	}
}

// markForDeletion sends the plain DELETE, tolerating an object already
// marked, and waits through a transfer still being applied to the object:
// GitLab refuses the mark with 400 "State cannot transition via ..." until
// the transfer's state machine lets go of it. gone reports that GitLab no
// longer has the object. The transfer refusal is matched on its status as
// well as its words, since the same words under another status are an answer
// this code has not seen. The tolerance of an object already marked is older
// than this function and matches on its words alone, as it did before: no
// run has recorded the status GitLab answers it with.
func markForDeletion(ctx context.Context, kind string, id int64, path string, steps deletionSteps) (gone bool, err error) {
	err = harness.Poll(ctx, transitionPollInterval, transitionWait, func() (bool, string, error) {
		markErr := steps.mark(ctx)
		switch {
		case markErr == nil:
			return true, "", nil
		case IsStatus(markErr, http.StatusNotFound):
			gone = true
			return true, "", nil
		case toolutil.ContainsAny(markErr, "already being deleted", "marked for deletion"):
			return true, "", nil
		case IsStatus(markErr, http.StatusBadRequest) && toolutil.ContainsAny(markErr, "State cannot transition"):
			return false, fmt.Sprintf("%s %d (%s) is in a transfer: %v", kind, id, path, markErr), nil
		default:
			return false, "", markErr
		}
	})
	if err != nil {
		return false, fmt.Errorf("marking %s %d (%s) for deletion: %w", kind, id, path, err)
	}
	return gone, nil
}

// UnprotectBranch removes the protection rule from a branch and waits until
// it is really gone, so the commits a test pushes next are not refused.
//
// The one-shot form of this was racy: under Docker load the unprotect call
// returned without error while the rule was still observable afterwards,
// because the change propagates through a background job, and the next
// commit failed with 403 "You are not allowed to push into this branch". So
// the call is made (it is idempotent), the Sidekiq queue is drained, and the
// rule is polled until GitLab answers 404 for it. A rule that never goes away
// is logged rather than failed, so the test's own assertion produces the
// message that names what it was trying to do.
func UnprotectBranch(e *harness.Env, project Project, branch string) {
	e.T.Helper()

	client := e.Client()
	if _, err := client.GL().ProtectedBranches.UnprotectRepositoryBranches(project.ID, branch, gl.WithContext(e.Ctx)); err != nil {
		e.T.Logf("unprotecting %q (idempotent, may already be unprotected): %v", branch, err)
	}
	DrainSidekiq(e.Ctx, client)

	wait := budget(e, unprotectWait, enterpriseUnprotectWait)
	pollCtx, cancel := context.WithTimeout(e.Ctx, wait)
	defer cancel()

	err := harness.Poll(pollCtx, branchPollInterval, wait, func() (bool, string, error) {
		_, resp, getErr := client.GL().ProtectedBranches.GetProtectedBranch(project.ID, branch, gl.WithContext(pollCtx))
		if getErr == nil {
			return false, fmt.Sprintf("branch %q still protected in project %d", branch, project.ID), nil
		}
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			return true, fmt.Sprintf("branch %q unprotected in project %d", branch, project.ID), nil
		}
		if resp == nil || resp.StatusCode >= http.StatusInternalServerError {
			return false, fmt.Sprintf("reading the protection of %q in project %d: %v", branch, project.ID, getErr), nil
		}
		return false, fmt.Sprintf("reading the protection of %q in project %d: HTTP %d", branch, project.ID, resp.StatusCode),
			fmt.Errorf("reading the protection of %q: %w", branch, getErr)
	})
	if err != nil {
		e.T.Logf("unprotecting %q did not converge within %s (not fatal): %v", branch, wait, err)
	}
}

// The waits a branch protection rule may take to disappear.
const (
	unprotectWait           = 30 * time.Second
	enterpriseUnprotectWait = 60 * time.Second
)

// The Sidekiq drain's bounds.
const (
	sidekiqDrainWait     = 15 * time.Second
	sidekiqDrainInterval = 250 * time.Millisecond
)

// DrainSidekiq waits until GitLab's background job queues are empty, or
// fifteen seconds have passed, or the context ends.
//
// Most of what a test waits for afterwards (a branch, a merge check, a
// pipeline, a search index) is written by one of those jobs, so an empty
// queue is the cheapest possible readiness signal and the wait is shorter for
// it. It is best effort: the metrics API needs an administrator, and a token
// that cannot read it simply returns at once.
func DrainSidekiq(ctx context.Context, client *gitlabclient.Client) {
	if !DrainSidekiqWithin(ctx, client, sidekiqDrainWait) && ctx.Err() == nil {
		log.Printf("e2e: Sidekiq still had jobs enqueued after %s; continuing", sidekiqDrainWait)
	}
}

// DrainSidekiqWithin is DrainSidekiq with the bound named by the caller, for
// a scenario that needs the queues empty rather than merely quieter: it
// reports whether they were seen empty before the bound or the context ran
// out. A token that cannot read the metrics API counts as drained, as it
// always has for DrainSidekiq, since nothing is known to be waiting; a read
// that failed because the context ended does not, since the queues were
// never seen.
func DrainSidekiqWithin(ctx context.Context, client *gitlabclient.Client, wait time.Duration) bool {
	deadline := time.Now().Add(wait)
	for time.Now().Before(deadline) {
		stats, _, err := client.GL().Sidekiq.GetJobStats(gl.WithContext(ctx))
		if err != nil {
			return ctx.Err() == nil
		}
		if stats == nil || stats.Jobs.Enqueued == 0 {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(sidekiqDrainInterval):
		}
	}
	return false
}
