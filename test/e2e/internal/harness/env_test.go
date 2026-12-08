// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// env_test.go covers the cleanup ledger every test's fixtures hang off,
// ported from the suite this replaces (resource_ledger_ce_test.go), and the
// subtests a scenario opens with Env.Run.

package harness

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
)

// TestNewDetached_Client_IsTheEnvsAndItsLedgerRunsAtTheEnd checks the Env a
// library's own test builds without a run: it reaches GitLab through the
// client it was given, names what it creates under a run of its own, knows
// nothing a probe would have learned, and still undoes what it registered
// when its test ends, which is what lets a builder that registers a deletion
// be driven against a stub.
func TestNewDetached_Client_IsTheEnvsAndItsLedgerRunsAtTheEnd(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("http://gitlab.test", stubToken, false)
	if err != nil {
		t.Fatalf("building a client: %v", err)
	}
	undone := 0

	t.Run("detached", func(t *testing.T) {
		e := NewDetached(t, client)

		if e.Client() != client {
			t.Error("Client() is not the client the Env was given")
		}
		if !strings.HasSuffix(e.RunID(), "-"+detachedPackage) {
			t.Errorf("RunID() = %q, want a run named after the %s package", e.RunID(), detachedPackage)
		}
		if name := e.Name("board"); !strings.Contains(name, e.RunID()) {
			t.Errorf("Name() = %q, want it scoped to the run %q", name, e.RunID())
		}
		if runtime := e.Runtime(); runtime.Username != "" || runtime.UserID != 0 || runtime.Version != "" {
			t.Errorf("Runtime() = %+v, want nothing a probe would have learned", runtime)
		}
		// The address is the one fact read off the client, so another
		// credential's client reaches the same instance.
		if got := e.Runtime().URL; got != "http://gitlab.test" {
			t.Errorf("Runtime().URL = %q, want the client's instance", got)
		}
		other, otherErr := e.ClientFor("glpat-other")
		if otherErr != nil || other.GL().BaseURL().String() != client.GL().BaseURL().String() {
			t.Errorf("ClientFor() reaches %v (%v), want the client's own base %s", other, otherErr, client.GL().BaseURL())
		}
		if e.Ctx.Err() != nil {
			t.Errorf("the Env's context is already done: %v", e.Ctx.Err())
		}
		e.Defer("stub object", func(context.Context) error {
			undone++
			return nil
		})
	})

	if undone != 1 {
		t.Errorf("the ledger ran %d cleanups when the test ended, want the one registered", undone)
	}
}

// TestNewDetachedWith_ToldFactsAndSettings_AnswersThemButNotTheAddress checks
// that a detached Env told what a probe and a configuration would have said
// answers with them, that the address stays the client's whatever the facts
// say, and that changing the caller's map or scopes afterwards changes nothing
// the Env holds.
func TestNewDetachedWith_ToldFactsAndSettings_AnswersThemButNotTheAddress(t *testing.T) {
	client, err := gitlabclient.NewClientWithToken("http://gitlab.test", stubToken, false)
	if err != nil {
		t.Fatalf("building a client: %v", err)
	}
	scopes := []string{"api"}
	values := map[string]string{binaryEnv: "/bin/standin"}

	e := NewDetachedWith(t, client, Detached{
		Runtime:  Runtime{URL: "http://elsewhere.test", Admin: true, Username: "root", UserID: 1, Scopes: scopes},
		Settings: values,
	})
	scopes[0] = "changed"
	values[binaryEnv] = "changed"

	runtime := e.Runtime()
	cases := []struct {
		name string
		got  any
		want any
	}{
		{name: "address", got: runtime.URL, want: "http://gitlab.test"},
		{name: "admin", got: runtime.Admin, want: true},
		{name: "user", got: runtime.Username, want: "root"},
		{name: "scopes", got: strings.Join(runtime.Scopes, ","), want: "api"},
		{name: "setting", got: e.Setting(binaryEnv), want: "/bin/standin"},
		{name: "run", got: strings.HasSuffix(e.RunID(), "-"+detachedPackage), want: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if testCase.got != testCase.want {
				t.Errorf("%s = %v, want %v", testCase.name, testCase.got, testCase.want)
			}
		})
	}
}

// TestNewDetachedWith_NoSettings_ReadsEverySettingAsUnset checks that a
// detached Env given no settings map answers every setting with nothing rather
// than failing on the missing map.
func TestNewDetachedWith_NoSettings_ReadsEverySettingAsUnset(t *testing.T) {
	e := NewDetachedWith(t, nil, Detached{})
	if got := e.Setting(binaryEnv); got != "" {
		t.Errorf("Setting(%s) = %q, want unset", binaryEnv, got)
	}
}

// TestNewDetachedWith_WithoutTelemetry_StartsChildrenWithoutIt checks that a
// detached Env told to run without telemetry starts its session children with
// none of the telemetry variables, so their sessions never wait for a span,
// and that one not told so still starts them with the run's receiver.
func TestNewDetachedWith_WithoutTelemetry_StartsChildrenWithoutIt(t *testing.T) {
	if len(telemetryVariables()) == 0 {
		t.Skip("no OTLP receiver could start, so no child carries telemetry either way")
	}
	for _, without := range []bool{false, true} {
		t.Run("without="+strconv.FormatBool(without), func(t *testing.T) {
			e := NewDetachedWith(t, nil, Detached{Settings: map[string]string{binaryEnv: os.Args[0]}, WithoutTelemetry: without})

			_, vars, err := newChild(e.inst, ServerConfig{Surface: SurfaceDynamic}, "glpat-detached", t.Name())
			if err != nil {
				t.Fatalf("newChild() error = %v", err)
			}
			for name := range telemetryVariables() {
				if _, set := vars[name]; set == without {
					t.Errorf("%s set = %t, want %t", name, set, !without)
				}
			}
		})
	}
}

// TestInstanceURLOf_NoClient_IsNoAddress checks a detached Env built with no
// client carries no instance address rather than failing to build.
func TestInstanceURLOf_NoClient_IsNoAddress(t *testing.T) {
	if got := instanceURLOf(nil); got != "" {
		t.Errorf("instanceURLOf(nil) = %q, want none", got)
	}
}

// TestLedger_MultipleRecords_CleansInReverseOrder checks that cleanups run
// last-in-first-out.
//
// The order is not a preference: a project created inside a group has to be
// removed before the group, and the ledger's only knowledge of that dependency
// is the order the two were registered in.
func TestLedger_MultipleRecords_CleansInReverseOrder(t *testing.T) {
	var l ledger
	var cleaned []string
	record := func(label string) ledgerRecord {
		return ledgerRecord{Label: label, Cleanup: func(context.Context) error {
			cleaned = append(cleaned, label)
			return nil
		}}
	}

	// Two ordered steps rather than two cases: the project first, then the
	// group, which is the order the cleanup order is read from.
	if err := l.register(record("project")); err != nil {
		t.Fatalf("register(project) error = %v, want nil", err)
	}
	if err := l.register(record("group")); err != nil {
		t.Fatalf("register(group) error = %v, want nil", err)
	}

	if failures := l.cleanupAll(context.Background(), t); len(failures) != 0 {
		t.Fatalf("cleanupAll() failures = %v, want none", failures)
	}
	if want := []string{"group", "project"}; strings.Join(cleaned, ",") != strings.Join(want, ",") {
		t.Fatalf("cleanup order = %v, want %v", cleaned, want)
	}
}

// TestLedger_List_ReturnsACopy checks that a caller reading the ledger cannot
// change what it will clean up.
func TestLedger_List_ReturnsACopy(t *testing.T) {
	var l ledger
	if err := l.register(ledgerRecord{Label: "project"}); err != nil {
		t.Fatalf("register() error = %v, want nil", err)
	}

	records := l.list()
	records[0].Label = "changed"

	if got := l.list()[0].Label; got != "project" {
		t.Fatalf("ledger record label = %q, want the original value", got)
	}
}

// TestLedger_ConcurrentRegister_KeepsEveryRecord checks that the ledger is
// safe for the fixtures a test builds from several goroutines.
//
// A dropped record is a resource nobody deletes, which the next run then trips
// over as a name that is already taken.
func TestLedger_ConcurrentRegister_KeepsEveryRecord(t *testing.T) {
	var l ledger
	var wg sync.WaitGroup

	for i := range 50 {
		wg.Go(func() {
			if err := l.register(ledgerRecord{Label: strconv.Itoa(i)}); err != nil {
				t.Errorf("register() error = %v, want nil", err)
				return
			}
		})
	}
	wg.Wait()

	if got := len(l.list()); got != 50 {
		t.Fatalf("registered records = %d, want 50", got)
	}
}

// TestLedger_FailingCleanup_ReportsTheRecord checks that a cleanup failure
// names the resource it could not remove and carries the original cause.
//
// The label is deliberately built from the record's own fields and never from
// a URL: a cleanup failure is printed in CI logs, and a GitLab URL carrying a
// token in it would be printed with it.
func TestLedger_FailingCleanup_ReportsTheRecord(t *testing.T) {
	var l ledger
	if err := l.register(ledgerRecord{
		Label:     "project e2e-1",
		OwnerTest: "TestCommon_Projects",
		RunID:     "run-1",
		Cleanup:   func(context.Context) error { return errors.New("delete failed") },
	}); err != nil {
		t.Fatalf("register() error = %v, want nil", err)
	}

	failures := l.cleanupAll(context.Background(), t)
	if len(failures) != 1 {
		t.Fatalf("failures = %d, want 1", len(failures))
	}
	for _, fragment := range []string{`label="project e2e-1"`, `owner="TestCommon_Projects"`, `run_id="run-1"`, "delete failed"} {
		t.Run(fragment, func(t *testing.T) {
			if !strings.Contains(failures[0].Error(), fragment) {
				t.Fatalf("failure message = %q, want it to carry %q", failures[0].Error(), fragment)
			}
		})
	}
}

// TestLedger_SecondCleanup_DoesNothing checks that cleanup is idempotent.
//
// A test that cleans up early and then ends would otherwise have its t.Cleanup
// delete everything a second time, which on GitLab is a 404 for every record
// and a wall of failures that mean nothing.
func TestLedger_SecondCleanup_DoesNothing(t *testing.T) {
	var l ledger
	calls := 0
	if err := l.register(ledgerRecord{Label: "project", Cleanup: func(context.Context) error {
		calls++
		return nil
	}}); err != nil {
		t.Fatalf("register() error = %v, want nil", err)
	}

	l.cleanupAll(context.Background(), t)
	l.cleanupAll(context.Background(), t)

	if calls != 1 {
		t.Fatalf("cleanup calls = %d, want 1", calls)
	}
}

// TestLedger_RegisterAfterCleanup_IsRefused checks that a record offered after
// the cleanups have run is reported rather than accepted.
//
// Accepting it would mean the resource is recorded and never removed, and
// nothing would say so: the ledger would look as though it had done its work.
func TestLedger_RegisterAfterCleanup_IsRefused(t *testing.T) {
	var l ledger

	l.cleanupAll(context.Background(), t)
	err := l.register(ledgerRecord{Label: "late"})

	if !errors.Is(err, errLedgerClosed) {
		t.Fatalf("register() error = %v, want %v", err, errLedgerClosed)
	}
}

// TestLedger_CancelledContext_StopsAndReportsIt checks that cleanup stops when
// its budget is gone rather than working through the rest with a context
// nothing can be done with.
//
// It runs under synctest so the budget can expire without the test waiting for
// it: the ledger's work here is in-process, so the fake clock advances the
// moment every goroutine is blocked.
func TestLedger_CancelledContext_StopsAndReportsIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var l ledger
		calls := 0
		for range 3 {
			if err := l.register(ledgerRecord{Label: "slow", Cleanup: func(ctx context.Context) error {
				calls++
				<-ctx.Done()
				return nil
			}}); err != nil {
				t.Fatalf("register() error = %v, want nil", err)
			}
		}

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		failures := l.cleanupAll(ctx, t)

		if calls != 1 {
			t.Fatalf("cleanup calls = %d, want 1: the ledger should stop at the first expired context", calls)
		}
		if len(failures) != 1 || !errors.Is(failures[0], context.DeadlineExceeded) {
			t.Fatalf("failures = %v, want the expired context", failures)
		}
	})
}

// TestEnvRun_Subtest_IsHandedAnEnvOfItsOwn checks the Env a subtest opened
// with Run is given: bound to the subtest, named after it, on the parent's
// run, with a context that ends with the subtest and a ledger that is undone
// when the subtest ends rather than with the parent.
func TestEnvRun_Subtest_IsHandedAnEnvOfItsOwn(t *testing.T) {
	env := newEnv(t, offlineInstance())

	var child *Env
	var owners []string
	undone := 0
	passed := env.Run("case", func(e *Env) {
		child = e
		e.Defer("case object", func(context.Context) error {
			undone++
			return nil
		})
		for _, record := range e.ledger.list() {
			owners = append(owners, record.OwnerTest)
		}
		if e.Ctx.Err() != nil {
			e.T.Errorf("the subtest's context is already done: %v", e.Ctx.Err())
		}
	})

	if !passed {
		t.Fatal("Run() = false for a subtest that asserted nothing it failed")
	}
	if child.T == env.T || child.T.Name() != t.Name()+"/case" {
		t.Errorf("the subtest's Env is bound to %q, want its own test %q", child.T.Name(), t.Name()+"/case")
	}
	if child.RunID() != env.RunID() {
		t.Errorf("the subtest's run ID is %q, want the parent's %q", child.RunID(), env.RunID())
	}
	if child.Name("project") == env.Name("project") {
		t.Errorf("the subtest and its parent were handed the same name %q", child.Name("project"))
	}
	if undone != 1 {
		t.Errorf("%d cleanups had run when the subtest ended, want the one it registered", undone)
	}
	if !slices.Equal(owners, []string{t.Name() + "/case"}) {
		t.Errorf("the subtest's ledger records owners %v, want the subtest alone", owners)
	}
	if len(env.ledger.list()) != 0 {
		t.Errorf("the parent's ledger holds %d records the subtest registered", len(env.ledger.list()))
	}
	if child.Ctx.Err() == nil {
		t.Error("the subtest's context outlived the subtest")
	}
	if env.Ctx.Err() != nil {
		t.Errorf("the parent's context ended with its subtest: %v", env.Ctx.Err())
	}
}

// TestEnvRun_SerialParentHoldingALock_RunsItsSubtestBesideIt checks that a
// subtest of a test declared Serial that holds a lock enters the serial gate
// beside its parent and takes no lock of its own: re-taking either would wait
// for the parent, which waits for the subtest, and the run would hang.
func TestEnvRun_SerialParentHoldingALock_RunsItsSubtestBesideIt(t *testing.T) {
	env := newEnv(t, offlineInstance(), Serial(), Locks(LockInstanceGlobal))
	top := topLevelTest(t.Name())

	var holders int
	var alone string
	var lockFree bool
	env.Run("case", func(*Env) {
		gate.mu.Lock()
		holders, alone = gate.shared[top], gate.alone
		gate.mu.Unlock()
		if lockFree = lockFor(LockInstanceGlobal).TryLock(); lockFree {
			lockFor(LockInstanceGlobal).Unlock()
		}
	})

	if holders != 2 {
		t.Errorf("the test held %d slots of the gate while its subtest ran, want the parent's and the subtest's", holders)
	}
	if alone != top {
		t.Errorf("the gate was held alone by %q while the subtest ran, want the serial parent %q", alone, top)
	}
	if lockFree {
		t.Errorf("the %s lock was free while the subtest ran, want it held by the parent throughout", LockInstanceGlobal)
	}
	gate.mu.Lock()
	after := gate.shared[top]
	gate.mu.Unlock()
	if after != 1 {
		t.Errorf("the test holds %d slots of the gate after its subtest ended, want the parent's alone", after)
	}
}

// runCaseEnv is set only by [TestEnvRun_FailedVerb_EndsOnlyItsSubtest] for the
// child process it starts, naming nothing: its presence is the signal.
const runCaseEnv = "E2E_HARNESS_RUN_CASE"

// Lines the child process of [TestEnvRun_FailedVerb_EndsOnlyItsSubtest] logs
// to say how far it got.
const (
	runCaseSecondRan    = "the case after the failed one ran"
	runCaseParentWentOn = "the parent went on after its failed case"
)

// TestEnvRunCase_StartedByTheParent_RunsInAChildProcess runs two cases as
// subtests of one Env, the first failing a verb of a session the parent
// opened, and skips when no parent started it, which is every ordinary run.
func TestEnvRunCase_StartedByTheParent_RunsInAChildProcess(t *testing.T) {
	if os.Getenv(runCaseEnv) == "" {
		t.Skip("runs only as the child of a test that expects its first case to fail")
	}
	env := newEnv(t, offlineInstance())
	session := inProcessSession(t, env, newReadAndCompleteStub())

	env.Run("refused", func(e *Env) {
		session.In(e).ReadResource(unservedURI)
		e.T.Log(fatalCaseReturned)
	})
	env.Run("after", func(e *Env) {
		e.T.Log(runCaseSecondRan)
	})
	t.Log(runCaseParentWentOn)
}

// TestEnvRun_FailedVerb_EndsOnlyItsSubtest checks what the subtests a scenario
// opens with Run are for: a verb that fails a case ends that case alone, the
// next case still runs and the parent goes on after both, where a verb of the
// parent's own session would have ended the parent from the subtest's
// goroutine, which the testing package refuses with a panic.
//
// A failing subtest fails its parent, so the outcome is read from a child test
// process, as the fatal cases are.
func TestEnvRun_FailedVerb_EndsOnlyItsSubtest(t *testing.T) {
	args := []string{"-test.run=^TestEnvRunCase_StartedByTheParent_RunsInAChildProcess$", "-test.count=1", "-test.v=true"}
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "-test.gocoverdir=") {
			args = append(args, arg)
		}
	}
	// #nosec G204 G702 -- the binary is this test binary, and the arguments are
	// constants plus the coverage flag it was itself started with.
	cmd := exec.CommandContext(t.Context(), os.Args[0], args...)
	cmd.Env = append(os.Environ(), runCaseEnv+"=1")
	raw, err := cmd.CombinedOutput()
	out := string(raw)
	if _, exited := errors.AsType[*exec.ExitError](err); !exited {
		t.Fatalf("the child process did not fail its failed case (%v):\n%s", err, out)
	}

	const parent = "TestEnvRunCase_StartedByTheParent_RunsInAChildProcess"
	for _, want := range []string{
		"--- FAIL: " + parent + "/refused",
		"resources/read " + unservedURI + ": ",
		"--- PASS: " + parent + "/after",
		runCaseSecondRan,
		runCaseParentWentOn,
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(out, want) {
				t.Errorf("the child printed:\n%s\nwant it to hold %q", out, want)
			}
		})
	}
	for _, unwanted := range []string{fatalCaseReturned, "FailNow on a parent test"} {
		t.Run("not "+unwanted, func(t *testing.T) {
			if strings.Contains(out, unwanted) {
				t.Errorf("the child printed:\n%s\nwant nothing holding %q", out, unwanted)
			}
		})
	}
}
