// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// env_test.go covers the cleanup ledger every test's fixtures hang off,
// ported from the suite this replaces (resource_ledger_ce_test.go).

package harness

import (
	"context"
	"errors"
	"os"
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
