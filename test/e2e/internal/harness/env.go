// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// env.go is what a test holds: a context that ends with it, names nothing else
// will take, and a ledger of what it must undo.
//
// Creating an Env is also the first harness entry point, so it is what
// triggers the bootstrap. A package whose tests are all filtered out therefore
// never reaches GitLab at all, which is the property that makes -test.list
// offline and a filtered run free.

package harness

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// errLedgerClosed is returned by a ledger asked to record a cleanup after it
// has already run its cleanups.
var errLedgerClosed = errors.New("cleanup ledger closed")

// cleanupBudget bounds everything one test undoes, and enterpriseCleanupBudget
// is the same bound on a licensed instance, where deleting a project or a
// group takes measurably longer.
const (
	cleanupBudget           = 60 * time.Second
	enterpriseCleanupBudget = 180 * time.Second
)

// Env is one test's handle on the harness.
type Env struct {
	// T is the test this Env belongs to.
	T *testing.T
	// Ctx is cancelled when the test ends, so anything the test started stops
	// with it.
	Ctx context.Context

	runID    string
	ledger   *ledger
	inst     *instance
	recorder *envRecorder
}

// New prepares the harness for one test and returns its Env.
//
// The first call of a package runs the bootstrap: the probe, the runtime guard
// and the preparation the instance needs before the first write. A test whose
// declared Needs this run does not provide is skipped here, before it has
// changed anything.
func New(t *testing.T, opts ...Option) *Env {
	t.Helper()
	return newEnv(t, bootstrap(t), opts...)
}

// newEnv prepares one test's Env against an instance the caller already
// resolved.
//
// It is split from New so that the harness's own tests, which drive the real
// binary against a stub GitLab, can build an Env without the package-wide
// bootstrap a real run goes through. Everything a test observes is here; New
// is the resolution of the instance and nothing else.
func newEnv(t *testing.T, inst *instance, opts ...Option) *Env {
	t.Helper()

	var options envOptions
	for _, opt := range opts {
		opt(&options)
	}

	env := &Env{T: t, runID: inst.runID, ledger: &ledger{}, inst: inst}
	env.recorder = newEnvRecorder(env)
	// Registered before anything else, and therefore run after everything
	// else: t.Cleanup is last-in-first-out, so by the time the record is
	// written the ledger has undone what the test created and the calls that
	// undoing made are in the buffer too. It is also registered before the
	// needs are checked, so a test skipped for want of a runner still writes
	// the skip line that says so.
	t.Cleanup(env.recorder.flush)

	requireNeeds(t, inst, options.needs, env.recorder)

	// Registered in this order on purpose: t.Cleanup runs last-in-first-out,
	// so the ledger's undo work still holds every lock the test declared, and
	// the gate is only given back once that work is done.
	release := gate.enter(topLevelTest(t.Name()), options.serial)
	t.Cleanup(release)
	unlock := acquireLocks(options.locks)
	t.Cleanup(unlock)

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	env.Ctx = ctx

	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), inst.cleanupBudget())
		defer cleanupCancel()
		env.ledger.cleanupAll(cleanupCtx, t)
	})
	return env
}

// detachedPackage is the package a detached Env's run ID is named after, so a
// name one hands out cannot be mistaken for a real package's.
const detachedPackage = "detached"

// NewDetached prepares an Env against a GitLab the caller already holds a
// client for, with none of the bootstrap [New] runs: no probe, no runtime
// guard, no preparation of the instance, and a run ID of its own.
//
// It is for the libraries' own tests. The fixture library's builders take an
// Env, so without one a test could drive only the halves of a builder that
// take a client, and the half that turns an Env into those arguments (which
// branch a deployment names, which project a board goes in) would be proven by
// nothing short of a Docker run. A scenario never calls it: one that skipped
// the bootstrap would run against an instance nobody guarded, which is why the
// harness's source gate refuses it under test/e2e/gitlab.
//
// What a probe would have learned is left at its zero value, so everything
// the Env answers from it (the tier, the user, the version) answers nothing,
// and a test that needs a real answer belongs in a real run. The one fact it
// does carry is the instance's address, read off the client, which is what
// [Env.ClientFor] builds another credential's client for.
func NewDetached(t *testing.T, client *gitlabclient.Client) *Env {
	t.Helper()
	return NewDetachedWith(t, client, Detached{})
}

// Detached is what a detached Env is told in place of the bootstrap: the facts
// a probe would have learned and the settings a run would have resolved.
type Detached struct {
	// Runtime stands in for the probe's answers. Its URL is ignored: the
	// address is always the one read off the client, so a test cannot point
	// the Env at one instance and its client at another.
	Runtime Runtime
	// Settings stand in for the run's configuration, read by [Env.Setting]
	// and by every session the Env starts. E2E_SERVER_BINARY among them names
	// the program a session runs, which is how a library's own test drives a
	// session against a stand-in rather than the server.
	Settings map[string]string
	// WithoutTelemetry starts every session the Env opens without the
	// telemetry variables, for a stand-in that exports no spans: its calls are
	// then recorded as unobserved at once, rather than after the flush has
	// waited its whole budget for a span that cannot come.
	WithoutTelemetry bool
}

// NewDetachedWith is [NewDetached] told what the probe and the configuration
// would have said, for a library test whose builder asks either: one that
// needs an administrator skips on a detached Env that is not one, and one that
// opens a session needs a binary to start.
//
// The same source gate refuses it under test/e2e/gitlab, for the same reason.
func NewDetachedWith(t *testing.T, client *gitlabclient.Client, detached Detached) *Env {
	t.Helper()
	facts := runtimeFacts(detached.Runtime)
	facts.URL = instanceURLOf(client)
	facts.Scopes = slices.Clone(facts.Scopes)
	values := maps.Clone(detached.Settings)
	if values == nil {
		values = map[string]string{}
	}
	return newEnv(t, &instance{
		settings:    settings{values: values},
		requirement: Any,
		pkg:         detachedPackage,
		runID:       configuredRunID(time.Now(), "", detachedPackage),
		facts:       facts,
		client:      client,

		withoutTelemetry: detached.WithoutTelemetry,
	})
}

// instanceURLOf is the instance a client was built for: its API base with the
// v4 path taken off, which is the address the client constructors take. A
// missing client has none.
func instanceURLOf(client *gitlabclient.Client) string {
	if client == nil {
		return ""
	}
	base := *client.GL().BaseURL()
	base.Path = strings.TrimSuffix(base.Path, apiV4Path)
	return strings.TrimSuffix(base.String(), "/")
}

// apiV4Path is the path client-go appends to an instance's address.
const apiV4Path = "api/v4/"

// Skipf ends this test with a reason the record carries.
//
// The testing package keeps a skip's reason to itself, so a test that calls
// t.Skip directly is written down as skipped with no reason. This is how a
// test says why, and the coverage report then reads "absent because there was
// no runner" rather than an empty cell.
func (e *Env) Skipf(format string, args ...any) {
	e.T.Helper()
	reason := fmt.Sprintf(format, args...)
	e.recorder.noteSkip(reason)
	e.T.Skip(reason)
}

// Run runs fn as a subtest of this test named name, handing it an Env bound to
// the subtest, and reports whether the subtest passed, as [testing.T.Run]
// does.
//
// It is how a scenario runs the cases of a loop as named subtests. A harness
// verb reports through the test of the Env its session belongs to and ends that
// test on a failed assertion, so a case run under e.T.Run with the parent's
// session would end the parent from the subtest's goroutine, which the testing
// package refuses. The subtest's Env is its own in every way a test observes:
// its context ends with the subtest, what it defers is undone when the subtest
// ends (while the parent still holds every lock it declared), its names carry
// the subtest's name as far as the 40-character slug of a test name reaches
// (a parent with a long name fills the slug before the subtest's part) and its
// calls are recorded under it. What it shares with
// the parent is the instance and the test's place in the serial gate, which is
// counted per top-level test, so a subtest of a test declared [Serial] enters
// beside its parent rather than waiting for the parent to leave. It declares no
// needs and takes no locks of its own: the parent already passed the first and
// holds the second for as long as the subtest runs.
//
// A session the parent opened is handed to the subtest with [Session.In].
func (e *Env) Run(name string, fn func(*Env)) bool {
	e.T.Helper()
	return e.T.Run(name, func(t *testing.T) {
		fn(newEnv(t, e.inst))
	})
}

// RunID returns the identifier every name this test hands out carries.
func (e *Env) RunID() string { return e.runID }

// Name returns a GitLab-safe name for a resource this test is about to
// create, scoped to the run so a sweep can recognize it later.
func (e *Env) Name(prefix string) string {
	return uniqueName(e.runID, prefix+"-"+sanitizeTestName(e.T.Name()))
}

// Defer records how to undo something the test created. Cleanups run in
// reverse order when the test ends, inside one bounded context, so a child
// resource is removed before the parent it hangs off.
//
// A failure is reported and does not stop the rest: the whole point of the
// ledger is that one object nobody can delete does not strand every object
// registered before it.
func (e *Env) Defer(label string, cleanup func(context.Context) error) {
	e.T.Helper()
	err := e.ledger.register(ledgerRecord{
		Label:     label,
		OwnerTest: e.T.Name(),
		RunID:     e.runID,
		CreatedAt: time.Now(),
		Cleanup:   cleanup,
	})
	if err != nil {
		e.T.Errorf("recording cleanup: %v", err)
	}
}

// ledgerRecord is one thing a test has to undo.
type ledgerRecord struct {
	// Label says what the resource is, in words a failure message can carry.
	Label string
	// OwnerTest is the test that created it.
	OwnerTest string
	// RunID scopes it to one run.
	RunID string
	// CreatedAt is when it was recorded.
	CreatedAt time.Time
	// Cleanup removes it. A nil Cleanup records the resource without
	// promising to delete it, which is what a fixture that outlives the test
	// does.
	Cleanup func(context.Context) error
}

// describe returns a label for a cleanup failure that names the resource and
// carries no credential: a record's own fields are the only thing printed,
// never the URL a token might be embedded in.
func (r ledgerRecord) describe() string {
	return fmt.Sprintf("label=%q owner=%q run_id=%q", r.Label, r.OwnerTest, r.RunID)
}

// ledger records what one test must undo and undoes it once.
type ledger struct {
	mu      sync.Mutex
	records []ledgerRecord
	cleaned bool
}

// register adds a record, refusing one offered after the cleanups have run: a
// late registration would be silently dropped otherwise, and the resource it
// names would be left behind with nothing to say so.
func (l *ledger) register(record ledgerRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.cleaned {
		return fmt.Errorf("register %s: %w", record.describe(), errLedgerClosed)
	}
	l.records = append(l.records, record)
	return nil
}

// list returns a copy of what has been registered, so a caller reading the
// ledger cannot change it.
func (l *ledger) list() []ledgerRecord {
	l.mu.Lock()
	defer l.mu.Unlock()

	return slices.Clone(l.records)
}

// cleanupAll runs every cleanup in reverse registration order and returns what
// failed. It is idempotent: a second call does nothing, so a test that cleans
// up early is not cleaned up twice by its own t.Cleanup.
//
// It stops at a cancelled context rather than working through the rest with a
// context nothing can be done with, and reports that as a failure of its own.
func (l *ledger) cleanupAll(ctx context.Context, tb testing.TB) []error {
	tb.Helper()

	l.mu.Lock()
	if l.cleaned {
		l.mu.Unlock()
		return nil
	}
	l.cleaned = true
	records := slices.Clone(l.records)
	l.mu.Unlock()

	failures := make([]error, 0)
	for _, record := range slices.Backward(records) {
		if record.Cleanup == nil {
			continue
		}
		if err := record.Cleanup(ctx); err != nil {
			failure := fmt.Errorf("cleanup %s: %w", record.describe(), err)
			failures = append(failures, failure)
			tb.Logf("e2e cleanup failed: %v", failure)
		}
		if ctx.Err() != nil {
			failures = append(failures, ctx.Err())
			tb.Logf("e2e cleanup stopped: %v", ctx.Err())
			break
		}
	}
	return failures
}
