// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// series_test.go covers the concurrency series: the guard that keeps it from
// taking the host down, the reasons it records for stopping, the batched
// admission, the steady phase, and a walk through the steps against fakes,
// with the whole thing driven against the stand-in binary once.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tenancy"
)

// TestEstimateRSS_FitsALineThroughThePeaks verifies the budget estimate is a
// straight line through the completed steps' peaks, and a proportional
// extrapolation when only one step exists to draw a line from.
//
// The estimate is what stands between the series and a host with no memory
// left, so the arithmetic is pinned exactly: a fit that under-estimated would
// start a step the host cannot hold.
func TestEstimateRSS_FitsALineThroughThePeaks(t *testing.T) {
	step := func(clients int, peak float64) SeriesStep {
		return SeriesStep{Clients: clients, RSSPeakMiB: peak}
	}
	cases := []struct {
		name   string
		steps  []SeriesStep
		next   int
		want   float64
		wantOK bool
	}{
		{name: "nothing to estimate from", next: 2},
		{
			name: "one step extrapolates in proportion", steps: []SeriesStep{step(1, 200)},
			next: 5, want: 1000, wantOK: true,
		},
		// In proportion per credential: a first step of two is divided by
		// two before it is multiplied out.
		{
			name: "one step of several credentials extrapolates per credential", steps: []SeriesStep{step(2, 300)},
			next: 5, want: 750, wantOK: true,
		},
		{
			name: "two steps fix slope and intercept", steps: []SeriesStep{step(1, 220), step(2, 290)},
			next: 5, want: 500, wantOK: true,
		},
		{
			name:  "least squares over noisy steps",
			steps: []SeriesStep{step(1, 210), step(2, 300), step(5, 480), step(10, 860)},
			// The fit through those four is 71.12 per credential over a
			// 142.45 base, by hand: slope (4*11810 - 18*1850) / (4*130 - 18*18).
			next: 20, want: 1564.898, wantOK: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := estimateRSS(tc.steps, tc.next)
			if ok != tc.wantOK {
				t.Fatalf("estimateRSS ok = %v, want %v", ok, tc.wantOK)
			}
			if round(got) != tc.want {
				t.Errorf("estimateRSS = %v, want %v", round(got), tc.want)
			}
		})
	}
}

// TestBudgetStop_HoldsBackOnlyWhatWouldNotFit verifies the guard is silent
// with no budget or nothing to estimate from, and otherwise stops exactly
// when the estimate exceeds the budget, recording what it estimated.
func TestBudgetStop_HoldsBackOnlyWhatWouldNotFit(t *testing.T) {
	two := []SeriesStep{{Clients: 1, RSSPeakMiB: 220}, {Clients: 2, RSSPeakMiB: 290}}
	cases := []struct {
		name   string
		budget float64
		steps  []SeriesStep
		next   int
		want   *SeriesStop
	}{
		{name: "no budget", budget: 0, steps: two, next: 1000},
		{name: "nothing measured yet", budget: 100, steps: nil, next: 1},
		{name: "fits", budget: 1000, steps: two, next: 5},
		{name: "exactly the budget fits", budget: 500, steps: two, next: 5},
		{
			name: "does not fit", budget: 1000, steps: two, next: 20,
			want: &SeriesStop{Kind: stopBudget, NextClients: 20, EstimateMiB: 1550},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &runner{budgetMiB: tc.budget}
			if got := r.budgetStop(tc.steps, tc.next); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("budgetStop = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestSeriesStop_RecordsSkippedStepsAndTheSentence verifies the two ways a
// series marks its end: before a step, which skips it and everything after,
// and after one, which skips only what follows; and that each kind of stop
// reads as the sentence the record and the terminal carry.
func TestSeriesStop_RecordsSkippedStepsAndTheSentence(t *testing.T) {
	fresh := func() SeriesScenario {
		return SeriesScenario{Clients: []int{1, 2, 5, 10}, BudgetMiB: 800, StoppedAt: 2}
	}

	t.Run("before a step", func(t *testing.T) {
		s := fresh()
		s.stopBefore(2, &SeriesStop{Kind: stopBudget, NextClients: 5, EstimateMiB: 900})
		if !reflect.DeepEqual(s.Skipped, []int{5, 10}) {
			t.Errorf("Skipped = %v, want the step and everything after", s.Skipped)
		}
		want := "stopped at 2 credentials: the next step (5) was estimated at 900 MiB against a budget of 800 MiB"
		if s.StopReason != want {
			t.Errorf("StopReason = %q, want %q", s.StopReason, want)
		}
	})

	t.Run("after a step", func(t *testing.T) {
		s := fresh()
		s.stopAfter(1, &SeriesStop{Kind: stopLatency, P99Ms: 31000})
		if !reflect.DeepEqual(s.Skipped, []int{5, 10}) {
			t.Errorf("Skipped = %v, want everything after the step", s.Skipped)
		}
		if !strings.Contains(s.StopReason, "p99 reached 31000 ms") || !strings.Contains(s.StopReason, "30000 ms ceiling") {
			t.Errorf("StopReason = %q, want the tail and the ceiling named", s.StopReason)
		}
	})

	t.Run("after the last step", func(t *testing.T) {
		s := fresh()
		s.stopAfter(3, &SeriesStop{Kind: stopLatency, P99Ms: 31000})
		if len(s.Skipped) != 0 {
			t.Errorf("Skipped = %v, want nothing after the last step", s.Skipped)
		}
	})

	t.Run("a failure", func(t *testing.T) {
		s := fresh()
		s.stopBefore(3, &SeriesStop{Kind: stopFailure, NextClients: 10, Error: "cold tools/list for client 7: refused"})
		if !strings.Contains(s.StopReason, "next step (10) failed: cold tools/list for client 7: refused") {
			t.Errorf("StopReason = %q, want the failure named", s.StopReason)
		}
	})
}

// TestCPUPerCall_PublishesOnlyWhatWasMeasured verifies the per-call figure
// follows the same honesty rule as the scenario CPU figures: an unanswered
// or backwards sample, or a phase with no completed call, publishes nothing
// and says why.
func TestCPUPerCall_PublishesOnlyWhatWasMeasured(t *testing.T) {
	cases := []struct {
		name       string
		start, end cpuSample
		calls      int
		want       float64
		wantNote   string
	}{
		{name: "measured", start: cpuSample{seconds: 1, ok: true}, end: cpuSample{seconds: 3, ok: true}, calls: 400, want: 5},
		{name: "start unanswered", start: cpuSample{}, end: cpuSample{seconds: 3, ok: true}, calls: 400, wantNote: "did not answer"},
		{name: "end unanswered", start: cpuSample{seconds: 1, ok: true}, end: cpuSample{}, calls: 400, wantNote: "did not answer"},
		{name: "fell between samples", start: cpuSample{seconds: 3, ok: true}, end: cpuSample{seconds: 1, ok: true}, calls: 400, wantNote: "fell between"},
		// A phase that consumed no processor time between two answered
		// samples measured zero, which is a figure and not a missing one.
		{name: "no time consumed", start: cpuSample{seconds: 3, ok: true}, end: cpuSample{seconds: 3, ok: true}, calls: 400, want: 0},
		{name: "no calls", start: cpuSample{seconds: 1, ok: true}, end: cpuSample{seconds: 3, ok: true}, calls: 0, wantNote: "no call completed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, notes := cpuPerCall(tc.start, tc.end, tc.calls)
			if got != tc.want {
				t.Errorf("cpuPerCall = %v, want %v", got, tc.want)
			}
			switch {
			case tc.wantNote == "" && len(notes) != 0:
				t.Errorf("notes = %v, want none", notes)
			case tc.wantNote != "" && (len(notes) != 1 || !strings.Contains(notes[0], tc.wantNote)):
				t.Errorf("notes = %v, want one saying %q", notes, tc.wantNote)
			}
		})
	}
}

// methodConn is a client connection that counts calls per method and fails
// the one method it is told to.
type methodConn struct {
	mu     sync.Mutex
	calls  map[string]int
	fail   string
	closed atomic.Bool
}

func (c *methodConn) call(_ context.Context, method string, _ map[string]any) ([]byte, error) {
	c.mu.Lock()
	if c.calls == nil {
		c.calls = map[string]int{}
	}
	c.calls[method]++
	c.mu.Unlock()
	if method == c.fail {
		return nil, errors.New("refused " + method)
	}
	return []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`), nil
}

func (c *methodConn) close() { c.closed.Store(true) }

// count reports how often a method was called.
func (c *methodConn) count(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[method]
}

// forTurns bounds a steady phase by the work itself: every worker takes
// exactly n turns and the phase ends when the last of them has.
//
// This is the test's own bound, and the whole of what it buys is that the
// counts below are arithmetic rather than a measurement of the machine the
// test happens to run on. The series itself is bounded by untilDeadline, and
// the reason it is stays with that function.
func forTurns(n int) phaseBound {
	return func(turn int) bool { return turn < n }
}

// TestSteadyLoad_AlternatesMethodsAndTimesEveryCall verifies the steady phase
// runs every worker for its whole bound, alternating the two methods starting
// with tools/call, records a duration for every call that was answered and
// none for the ones that were not, and one note per method whose calls failed.
//
// Bounded by turns rather than by a duration, which is what makes each of
// those an equality. Driven by a 60 ms deadline it could only assert that
// something had happened by then, and on a runner where the goroutines were
// not scheduled inside the window nothing had: both methods came back at zero
// and the test failed for a reason that was never about steadyLoad (issue
// 775). What the phase does with a real deadline is left to the one test that
// asks only that it stops, and to the benchmark itself, where the wall clock
// is the measurement rather than the assertion.
func TestSteadyLoad_AlternatesMethodsAndTimesEveryCall(t *testing.T) {
	call, err := callFor(surfaceDynamic)
	if err != nil {
		t.Fatalf("callFor: %v", err)
	}
	cases := []struct {
		name     string
		turns    int
		parallel int
		// Per connection, over all of its workers: a turn is a tools/call on
		// an even count and a tools/list on an odd one.
		wantCalls, wantLists int
	}{
		{name: "whole alternations", turns: 4, parallel: 2, wantCalls: 4, wantLists: 4},
		{name: "an odd bound ends one call ahead", turns: 3, parallel: 1, wantCalls: 2, wantLists: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			healthy := &methodConn{}
			broken := &methodConn{fail: methodToolsList}
			conns := []*clientConn{{rpc: healthy, label: "a"}, {rpc: broken, label: "b"}}

			// A bound of a few turns ends the phase on its own; one that never
			// does is a worker no longer counting its turns.
			var out loadOutcome
			finishWithin(t, 10*time.Second, "a phase of a few turns", func() {
				out = steadyLoad(t.Context(), conns, tc.parallel, forTurns(tc.turns), call)
			})

			// Both connections are driven the same way, whatever they answer:
			// a failing method is retried on its turn and does not cost the
			// connection its share of the phase.
			alternated := func(who string, conn *methodConn) {
				t.Helper()
				if calls, lists := conn.count(methodToolsCall), conn.count(methodToolsList); calls != tc.wantCalls || lists != tc.wantLists {
					t.Errorf("the %s connection took %d calls and %d lists, want %d and %d over %d workers of %d turns",
						who, calls, lists, tc.wantCalls, tc.wantLists, tc.parallel, tc.turns)
				}
			}
			alternated("healthy", healthy)
			alternated("broken", broken)
			// Both connections answer tools/call and only the healthy one
			// answers tools/list, so a duration per answered call is twice the
			// one and once the other. A failed call is timed and not recorded.
			if got := len(out.samples[methodToolsCall]); got != 2*tc.wantCalls {
				t.Errorf("%d tools/call durations recorded, want %d", got, 2*tc.wantCalls)
			}
			if got := len(out.samples[methodToolsList]); got != tc.wantLists {
				t.Errorf("%d tools/list durations recorded, want %d from the healthy connection alone", got, tc.wantLists)
			}
			// The note carries the reason as well as the count, since the
			// reason is what a reader acts on.
			wantNote := strconv.Itoa(tc.wantLists) + " tools/list calls failed: refused " + methodToolsList
			if len(out.notes) != 1 || !strings.Contains(out.notes[0], wantNote) {
				t.Errorf("notes = %v, want one saying %q", out.notes, wantNote)
			}
		})
	}
}

// TestSteadyLoad_CancelledContext_EndsEarly verifies a cancelled run stops
// the workers before the deadline instead of letting them spin on errors.
func TestSteadyLoad_CancelledContext_EndsEarly(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	conn := &methodConn{}
	started := time.Now()
	steadyLoad(ctx, []*clientConn{{rpc: conn}}, 1, untilDeadline(5*time.Second), toolCall{Name: "x"})
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Errorf("the phase ran %s on a cancelled context", elapsed)
	}
}

// fakeTarget is a target whose clients answer in memory: admission can be
// made to fail by index, a client's calls can be made to fail, and every
// call can be made to take a moment so a latency has something to measure.
type fakeTarget struct {
	addErr  map[int]error
	callErr map[int]error
	delay   time.Duration
	added   atomic.Int64
}

func (f *fakeTarget) start(context.Context) (time.Duration, error) { return 0, nil }

func (f *fakeTarget) addClient(_ context.Context, index int) (*clientConn, time.Duration, error) {
	if err := f.addErr[index]; err != nil {
		return nil, 0, err
	}
	f.added.Add(1)
	return &clientConn{rpc: &countingConn{err: f.callErr[index], delay: f.delay}, label: "client " + strconv.Itoa(index)}, 0, nil
}

func (f *fakeTarget) processes() []*os.Process { return []*os.Process{{Pid: os.Getpid()}} }
func (f *fakeTarget) goroutines() (int, error) { return 0, errors.New("not a process") }
func (f *fakeTarget) serverInfo() ServerInfo   { return ServerInfo{} }
func (f *fakeTarget) close()                   {}

// TestAdmit_WarmsEveryCredentialAndReportsTheFirstFailure verifies batched
// admission connects every index asked for, warms each with a tools/list,
// returns every connection it made so the caller can close them, and names
// the first failure.
func TestAdmit_WarmsEveryCredentialAndReportsTheFirstFailure(t *testing.T) {
	r := &runner{progress: progressFunc(false)}

	t.Run("all warm", func(t *testing.T) {
		tgt := &fakeTarget{}
		conns, err := r.admit(t.Context(), tgt, 2, 12)
		if err != nil {
			t.Fatalf("admit: %v", err)
		}
		if len(conns) != 10 || tgt.added.Load() != 10 {
			t.Errorf("admitted %d connections (%d added), want 10", len(conns), tgt.added.Load())
		}
		for i, conn := range conns {
			if conn.label != "client "+strconv.Itoa(i+2) {
				t.Errorf("conns[%d] is %q, want the indexes in order", i, conn.label)
			}
		}
	})

	t.Run("a cold list fails", func(t *testing.T) {
		tgt := &fakeTarget{callErr: map[int]error{1: errors.New("refused")}}
		conns, err := r.admit(t.Context(), tgt, 0, 3)
		if err == nil || !strings.Contains(err.Error(), "cold tools/list for client 1") {
			t.Errorf("admit = %v, want the cold list failure naming client 1", err)
		}
		if len(conns) != 3 {
			t.Errorf("admit returned %d connections, want all three so they can be closed", len(conns))
		}
	})

	// Two failures, and the one returned is the lower index whatever order the
	// warm-ups finished in: the first failure is the one that explains the rest.
	t.Run("two cold lists fail", func(t *testing.T) {
		tgt := &fakeTarget{callErr: map[int]error{1: errors.New("first refusal"), 2: errors.New("second refusal")}}
		_, err := r.admit(t.Context(), tgt, 0, 3)
		if err == nil || !strings.Contains(err.Error(), "cold tools/list for client 1: first refusal") {
			t.Errorf("admit = %v, want client 1's failure, the first of the two", err)
		}
	})

	t.Run("a client cannot be made", func(t *testing.T) {
		tgt := &fakeTarget{addErr: map[int]error{0: errors.New("no socket")}}
		conns, err := r.admit(t.Context(), tgt, 0, 2)
		if err == nil || !strings.Contains(err.Error(), "no socket") {
			t.Errorf("admit = %v, want the admission failure", err)
		}
		if len(conns) != 1 {
			t.Errorf("admit returned %d connections, want the one that was made", len(conns))
		}
	})
}

// answering returns a [scriptedConn] answer that fails the nth call with the
// nth error of script, and serves every call once script is spent.
func answering(script []error) func(string, int) error {
	return func(_ string, seen int) error {
		if seen <= len(script) {
			return script[seen-1]
		}
		return nil
	}
}

// TestColdList_RateRefusal_IsAskedAgainAndAnythingElseStands verifies how a
// credential's warm-up listing meets a refusal. The listing bucket the whole
// process shares refuses a herd of credentials past its burst and says to retry
// after a short backoff, so that refusal is asked again until the listing is
// served, the way a client asks; any other refusal or failure is returned at
// once, the authentication lockout carrying the same code at 429 among them,
// and so is the rate refusal when the context has ended.
func TestColdList_RateRefusal_IsAskedAgainAndAnythingElseStands(t *testing.T) {
	t.Parallel()
	refused := fmt.Errorf("tools/list: %w", rpcError{Code: rateLimitCode, Message: "rate limit exceeded for tools/list; retry after a short backoff"})
	busy := fmt.Errorf("tools/list: %w", rpcError{Code: tenancy.CodeUnavailable, Message: "busy"})
	broken := errors.New("connection reset")
	lockout := &httpStatusError{Method: methodToolsList, Status: httpTooManyRequests, RPC: &rpcError{Code: rateLimitCode, Message: "blocked"}}
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	// Every case the context does not end runs under a bound no answer here
	// comes near, so a coldList that asked again an answer it should have
	// returned (a listing served, another refusal) fails within seconds
	// instead of looping until the binary's own timeout. t.Cleanup rather than
	// defer, since the cases run in parallel after this function has returned.
	bounded, stop := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(stop)
	// The refusal asks for a short backoff, not none: a hundred credentials
	// refused at once and asking again with no pause would spin against the
	// bound until it refilled. Stated here as a floor rather than read off the
	// constant, which the timing check below reads and so cannot judge.
	if coldListBackoff < 100*time.Millisecond {
		t.Errorf("coldListBackoff = %s, want at least 100ms between asks", coldListBackoff)
	}
	for _, tc := range []struct {
		name      string
		ctx       context.Context
		script    []error
		wantErr   error
		wantCalls int64
	}{
		{name: "served at once", ctx: bounded, wantCalls: 1},
		{name: "a rate refusal is asked again until served", ctx: bounded, script: []error{refused, refused}, wantCalls: 3},
		{name: "another refusal stands", ctx: bounded, script: []error{busy}, wantErr: busy, wantCalls: 1},
		{name: "a failure stands", ctx: bounded, script: []error{broken}, wantErr: broken, wantCalls: 1},
		{name: "a lockout carrying the same code at 429 stands", ctx: bounded, script: []error{lockout}, wantErr: lockout, wantCalls: 1},
		{name: "a rate refusal stands once the context has ended", ctx: ended, script: []error{refused}, wantErr: refused, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			conn := &scriptedConn{answer: answering(tc.script)}
			started := time.Now()
			if err := coldList(tc.ctx, conn); !errors.Is(err, tc.wantErr) {
				t.Errorf("coldList = %v, want %v", err, tc.wantErr)
			}
			if got := conn.calls.Load(); got != tc.wantCalls {
				t.Errorf("%d calls, want %d", got, tc.wantCalls)
			}
			// Each ask again waits out the backoff first, which is what keeps
			// admission from answering a refusal with another request at once.
			if waited, least := time.Since(started), time.Duration(tc.wantCalls-1)*coldListBackoff; waited < least {
				t.Errorf("coldList returned after %s, want at least %s of backoff", waited, least)
			}
		})
	}
}

// seriesFixture is what walkSteps needs besides a target: a sampler over
// this test's own process, a profile client against an in-process listener,
// and a result shaped the way runSeries shapes it.
type seriesFixture struct {
	plan     scenarioPlan
	sampler  *sampler
	listener *recordedPprofClient
	profiler *pprofClient
	call     toolCall
	result   SeriesScenario
	conns    []*clientConn
}

// quickSettle shortens the quiet a step leaves the process before its settled
// reading, for the duration of one test.
//
// What is dropped is the wait, not the reading: the collection is still forced
// through the real profiling handlers, and the heap and resident set that come
// back are a real process's. The wait exists so the last responses of a server
// under a published run's load are off the wire before the reading, which is
// about the figure's accuracy; no test here asserts that figure's value, only
// that it was taken and is positive, and a step of a test's length leaves
// nearly nothing in flight to wait for. Half a second per step, several steps
// per test, for a digit no assertion reads.
func quickSettle(t *testing.T) {
	t.Helper()
	previous := settleDelay
	settleDelay = time.Millisecond
	t.Cleanup(func() { settleDelay = previous })
}

// newSeriesFixture builds the fixture for a plan over the given counts, with
// a steady phase short enough for a test.
func newSeriesFixture(t *testing.T, steps []int, budget float64) *seriesFixture {
	t.Helper()
	quickSettle(t)
	plan := scenarioPlan{
		ID: "http-dynamic-series", Transport: transportHTTP, Surface: surfaceDynamic,
		Parallel: 1, Steps: steps, StepDuration: 80 * time.Millisecond,
	}
	call, err := callFor(plan.Surface)
	if err != nil {
		t.Fatalf("callFor: %v", err)
	}
	self := os.Getpid()
	s := newSampler(t.Context(), 5*time.Millisecond, func() []int { return []int{self} })
	if _, sampleErr := s.current(); sampleErr != nil {
		t.Skipf("this platform does not report process statistics: %v", sampleErr)
	}
	s.start()
	t.Cleanup(s.stop)
	listener := newUnsampledPprofClient(t)
	return &seriesFixture{
		plan: plan, sampler: s, listener: listener, profiler: listener.client, call: call,
		result: SeriesScenario{
			ID: plan.ID, Transport: plan.Transport, Surface: plan.Surface, Parallel: plan.Parallel,
			StepSeconds: round(plan.StepDuration.Seconds()), Clients: plan.Steps, BudgetMiB: budget,
		},
	}
}

// walk runs the steps against a target and returns the result.
func (f *seriesFixture) walk(t *testing.T, r *runner, tgt target) SeriesScenario {
	t.Helper()
	r.walkSteps(t.Context(), seriesInput{
		plan: f.plan, tgt: tgt, profiler: f.profiler, sampler: f.sampler, call: f.call,
	}, &f.result, &f.conns)
	t.Cleanup(func() { closeConns(f.conns) })
	return f.result
}

// TestWalkSteps_EveryStepRuns_FillsEachOne walks three counts against a
// target that answers everything, with profiles written, and checks each
// step carries every figure the table and the charts read, the pool
// counters the driver knows, and the two profile paths.
func TestWalkSteps_EveryStepRuns_FillsEachOne(t *testing.T) {
	profiles := t.TempDir()
	r := &runner{progress: progressFunc(false), profilesDir: profiles}
	f := newSeriesFixture(t, []int{1, 2, 4}, 0)

	got := f.walk(t, r, &fakeTarget{})

	if len(got.Steps) != 3 || got.StopReason != "" || got.Stop != nil || len(got.Skipped) != 0 {
		t.Fatalf("result %+v, want three steps and no stop", got)
	}
	if got.StoppedAt != 4 {
		t.Errorf("StoppedAt = %d, want the last count", got.StoppedAt)
	}
	for i, step := range got.Steps {
		t.Run(strconv.Itoa(step.Clients), func(t *testing.T) {
			assertSeriesStep(t, f.plan, step, f.plan.Steps[i], profiles)
		})
	}
	assertAskedForACPUProfilePerStep(t, f, len(got.Steps))
	if len(f.conns) != 4 {
		t.Errorf("%d connections held at the end, want one per credential", len(f.conns))
	}
}

// TestWalkSteps_TheCPUProfileTakesItsShareOfTheStep verifies a step long
// enough for the share to matter asks the listener for the whole seconds
// inside its profiled share of the step.
//
// The fixture's own steps are under the whole-second floor, where any
// arithmetic arrives at one second; 1.6 seconds is the shortest step at which
// taking the share and dividing by it disagree, one second against two, and a
// profile running past the steady phase would sample the settle rather than
// the load.
func TestWalkSteps_TheCPUProfileTakesItsShareOfTheStep(t *testing.T) {
	r := &runner{progress: progressFunc(false), profilesDir: t.TempDir()}
	f := newSeriesFixture(t, []int{1}, 0)
	f.plan.StepDuration = 1600 * time.Millisecond

	f.walk(t, r, &fakeTarget{})

	var asked []string
	for _, uri := range f.listener.asked() {
		if strings.HasPrefix(uri, "/debug/pprof/profile") {
			asked = append(asked, uri)
		}
	}
	if len(asked) != 1 || asked[0] != "/debug/pprof/profile?seconds=1" {
		t.Errorf("the driver asked for %v, want one profile of the 1 whole second inside 80%% of 1.6 s", asked)
	}
}

// TestSettleDelay_IsAPauseNotAnImmediateRead verifies a step's process is left
// alone for a real interval before its settled reading, which is the whole of
// what separates a tenancy figure from the tail of the load.
func TestSettleDelay_IsAPauseNotAnImmediateRead(t *testing.T) {
	if settleDelay <= 0 {
		t.Errorf("settleDelay = %s, want a pause before the settled reading", settleDelay)
	}
}

// assertAskedForACPUProfilePerStep checks the driver asked the listener for
// one CPU profile per step, over the window a step of this plan's length
// gets.
//
// The window is asserted rather than waited out. It used to be neither: the
// sampled handler slept for whatever the driver asked and the step paid for
// it, so a driver asking for the wrong number of seconds cost a slower test
// and failed nothing. A phase this short is under the whole-second floor
// net/http/pprof imposes, so one second is what the plan's own arithmetic
// has to reach.
func assertAskedForACPUProfilePerStep(t *testing.T, f *seriesFixture, steps int) {
	t.Helper()
	want := "/debug/pprof/profile?seconds=" +
		strconv.Itoa(max(1, int(f.plan.StepDuration.Seconds()*profileFraction)))
	var asked []string
	for _, uri := range f.listener.asked() {
		if strings.HasPrefix(uri, "/debug/pprof/profile") {
			asked = append(asked, uri)
		}
	}
	if len(asked) != steps {
		t.Errorf("the listener answered %d CPU profile requests, want one per step: %v", len(asked), asked)
	}
	for _, uri := range asked {
		if uri != want {
			t.Errorf("the driver asked for %q, want %q", uri, want)
		}
	}
}

// assertSeriesStep checks one step carries every figure the table and the
// charts read, the pool counters the driver knows, and its two profiles on
// disk, with no note saying something was unavailable.
func assertSeriesStep(t *testing.T, plan scenarioPlan, step SeriesStep, wantClients int, profiles string) {
	t.Helper()
	if step.Clients != wantClients || step.Pool != (PoolCounters{Entries: step.Clients, Capacity: 4}) {
		t.Errorf("step %+v does not describe count %d in a pool of 4", step, wantClients)
	}
	if step.RSSMeanMiB <= 0 || step.RSSPeakMiB < step.RSSMeanMiB {
		t.Errorf("resident set mean %v peak %v, want both measured with the peak at least the mean", step.RSSMeanMiB, step.RSSPeakMiB)
	}
	if step.SettledHeapMiB <= 0 || step.SettledRSSMiB <= 0 {
		t.Errorf("settled heap %v resident %v, want both read once the load stopped", step.SettledHeapMiB, step.SettledRSSMiB)
	}
	if step.Calls == 0 || step.CallP50Ms < 0 || step.ListP50Ms < 0 {
		t.Errorf("latency %+v over %d calls, want a distribution per method", step, step.Calls)
	}
	if step.Goroutines < 1 {
		t.Errorf("goroutines = %d, want the listing's total", step.Goroutines)
	}
	want := StepProfiles{
		CPU:  plan.ID + "/" + strconv.Itoa(step.Clients) + ".cpu.pb.gz",
		Heap: plan.ID + "/" + strconv.Itoa(step.Clients) + ".heap.pb.gz",
	}
	if step.Profiles != want {
		t.Errorf("profiles = %+v, want %+v", step.Profiles, want)
	}
	for _, rel := range []string{step.Profiles.CPU, step.Profiles.Heap} {
		t.Run(rel, func(t *testing.T) {
			data, readErr := os.ReadFile(filepath.Join(profiles, filepath.FromSlash(rel))) //#nosec G304 -- a path this test built under its own temporary directory
			if readErr != nil {
				t.Errorf("profile %s was not written: %v", rel, readErr)
				return
			}
			if !isGzip(data) {
				t.Errorf("profile %s is not a compressed pprof file", rel)
			}
		})
	}
	for _, note := range step.Notes {
		if strings.Contains(note, "unavailable") {
			t.Errorf("note %q on a step where everything answered", note)
		}
	}
}

// TestWalkSteps_NoProfilesDirectory_TakesNone verifies a run that keeps no
// profiles asks the listener for none, and still reads the goroutine count.
func TestWalkSteps_NoProfilesDirectory_TakesNone(t *testing.T) {
	r := &runner{progress: progressFunc(false)}
	f := newSeriesFixture(t, []int{1}, 0)

	got := f.walk(t, r, &fakeTarget{})

	if len(got.Steps) != 1 {
		t.Fatalf("%d steps, want one", len(got.Steps))
	}
	if step := got.Steps[0]; step.Profiles != (StepProfiles{}) || step.Goroutines < 1 {
		t.Errorf("step %+v, want no profile paths and a goroutine count", step)
	}
}

// TestWalkSteps_BudgetStopsBeforeTheStepThatWouldNotFit verifies the budget
// guard holds back a step and everything after it, with the estimate and the
// budget in the reason, and that what ran is kept.
func TestWalkSteps_BudgetStopsBeforeTheStepThatWouldNotFit(t *testing.T) {
	r := &runner{progress: progressFunc(false), budgetMiB: 1}
	f := newSeriesFixture(t, []int{1, 2, 5}, 1)

	got := f.walk(t, r, &fakeTarget{})

	if len(got.Steps) != 1 || got.StoppedAt != 1 {
		t.Fatalf("result %+v, want the first step kept", got)
	}
	if got.Stop == nil || got.Stop.Kind != stopBudget || got.Stop.NextClients != 2 || got.Stop.EstimateMiB <= 1 {
		t.Errorf("Stop = %+v, want a budget stop before 2 credentials", got.Stop)
	}
	if !reflect.DeepEqual(got.Skipped, []int{2, 5}) {
		t.Errorf("Skipped = %v, want [2 5]", got.Skipped)
	}
	if !strings.Contains(got.StopReason, "stopped at 1 credentials") || !strings.Contains(got.StopReason, "against a budget of 1 MiB") {
		t.Errorf("StopReason = %q", got.StopReason)
	}
}

// TestWalkSteps_AdmissionFailure_KeepsWhatRan verifies a credential that
// cannot be admitted ends the series with the steps before it kept and the
// failure named, rather than measuring a pool that is only partly built.
func TestWalkSteps_AdmissionFailure_KeepsWhatRan(t *testing.T) {
	r := &runner{progress: progressFunc(false)}
	f := newSeriesFixture(t, []int{1, 3}, 0)

	got := f.walk(t, r, &fakeTarget{callErr: map[int]error{2: errors.New("refused")}})

	if len(got.Steps) != 1 || got.StoppedAt != 1 {
		t.Fatalf("result %+v, want the first step kept", got)
	}
	if got.Stop == nil || got.Stop.Kind != stopFailure || got.Stop.NextClients != 3 || !strings.Contains(got.Stop.Error, "client 2") {
		t.Errorf("Stop = %+v, want the admission failure before 3 credentials", got.Stop)
	}
	if !reflect.DeepEqual(got.Skipped, []int{3}) {
		t.Errorf("Skipped = %v, want [3]", got.Skipped)
	}
	if len(f.conns) != 3 {
		t.Errorf("%d connections held, want every one made so they are all closed", len(f.conns))
	}
}

// TestWalkSteps_LatencyCeiling_MakesTheStepTheLast lowers the ceiling to
// nothing, so the first step's tail is over it, and checks the series ends
// after that step with the tail in the reason.
func TestWalkSteps_LatencyCeiling_MakesTheStepTheLast(t *testing.T) {
	previous := latencyCeiling
	latencyCeiling = 0
	t.Cleanup(func() { latencyCeiling = previous })

	r := &runner{progress: progressFunc(false)}
	f := newSeriesFixture(t, []int{1, 2}, 0)

	// A call that takes a millisecond, so the tail is above a ceiling of
	// nothing; an instantaneous fake rounds to a p99 of zero.
	got := f.walk(t, r, &fakeTarget{delay: time.Millisecond})

	if len(got.Steps) != 1 || got.StoppedAt != 1 {
		t.Fatalf("result %+v, want the step that crossed the ceiling kept as the last", got)
	}
	if got.Stop == nil || got.Stop.Kind != stopLatency || got.Stop.P99Ms != got.Steps[0].CallP99Ms {
		t.Errorf("Stop = %+v, want a latency stop carrying the step's p99", got.Stop)
	}
	if !reflect.DeepEqual(got.Skipped, []int{2}) {
		t.Errorf("Skipped = %v, want [2]", got.Skipped)
	}
}

// TestCrossesLatencyCeiling_ATailAtTheCeilingHasNotCrossedIt pins the edge of
// the latency stop: a tail below the ceiling and a tail exactly at it keep the
// series going, and only one past it ends the series, as the stop sentence
// says ("above the ceiling"). A measured tail cannot be steered onto the edge,
// so the rule is asked directly, against the ceiling a run uses.
func TestCrossesLatencyCeiling_ATailAtTheCeilingHasNotCrossedIt(t *testing.T) {
	ceiling := float64(latencyCeiling.Milliseconds())
	for _, tc := range []struct {
		name  string
		p99Ms float64
		want  bool
	}{
		{name: "below the ceiling", p99Ms: ceiling - 0.001, want: false},
		{name: "exactly at the ceiling", p99Ms: ceiling, want: false},
		{name: "past the ceiling", p99Ms: ceiling + 0.001, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := crossesLatencyCeiling(tc.p99Ms); got != tc.want {
				t.Errorf("crossesLatencyCeiling(%v) = %v, want %v against a %v ms ceiling", tc.p99Ms, got, tc.want, ceiling)
			}
		})
	}
}

// settledShare is the share of a step's peak resident set under load that its
// settled live heap has to stay under for the reading to be the tenancy figure
// it claims to be.
//
// Half is deliberately loose. The process measured here is the test binary
// itself, whose resident set carries its own mapped text and the runtime's
// arenas beside a heap of a few mebibytes, so the real ratio is a small
// fraction of this. The number worth pinning is that the two are not the same
// measurement: on the reference host at a thousand credentials the peak
// resident set was seventeen times the live heap, and publishing the first as
// the second is the defect this reading exists to correct.
const settledShare = 0.5

// TestRunStep_SettledReading_IsAFractionOfThePeakUnderLoad verifies a step
// records what the process holds with nothing in flight, and that the figure
// is a different one from the peak it reached while serving.
//
// The whole step runs the way the driver runs it: a real steady phase, the
// resident set sampled from the kernel throughout, and the settled heap read
// through the real profiling handlers with a collection forced. Nothing here
// is a stand-in for the reading.
func TestRunStep_SettledReading_IsAFractionOfThePeakUnderLoad(t *testing.T) {
	r := &runner{progress: progressFunc(false)}
	f := newSeriesFixture(t, []int{1}, 0)

	step := r.runStep(t.Context(), stepInput{
		plan: f.plan, call: f.call, conns: []*clientConn{{rpc: &countingConn{}}},
		sampler: f.sampler, profiler: f.profiler, capacity: 1,
	})

	t.Logf("settled heap %.2f MiB, settled resident %.2f MiB, peak resident under load %.2f MiB",
		step.SettledHeapMiB, step.SettledRSSMiB, step.RSSPeakMiB)
	if step.SettledHeapMiB <= 0 {
		t.Fatalf("settled heap %v, want the live heap this process holds", step.SettledHeapMiB)
	}
	if step.SettledHeapMiB > step.RSSPeakMiB*settledShare {
		t.Errorf("settled heap %.2f MiB against a peak resident set of %.2f MiB under load: "+
			"the settled reading is not distinguishable from the load figure",
			step.SettledHeapMiB, step.RSSPeakMiB)
	}
	// The resident set is read at the same moment as the heap and holds
	// everything the heap does, so it cannot be the smaller of the two.
	if step.SettledRSSMiB < step.SettledHeapMiB {
		t.Errorf("settled resident %v under settled heap %v, which cannot be", step.SettledRSSMiB, step.SettledHeapMiB)
	}
	for _, note := range step.Notes {
		if strings.Contains(note, "settled") {
			t.Errorf("note %q on a step whose settled reading was taken", note)
		}
	}
}

// The delays patternConn answers with, on the step clock the test installs.
// They were real sleeps once, spaced so that no scheduling delay was expected
// to carry a call past a listing, and a loaded runner stalled one call long
// enough to do exactly that (a call's tail at 85 ms over a listing's at 81).
const (
	patternCallTail  = 20 * time.Millisecond
	patternListDelay = 10 * time.Millisecond
	patternListTail  = 80 * time.Millisecond
)

// fakeStepClock stands in for stepClock: it moves only when a request says
// how long it took, so every sample the step records is the delay the
// connection chose and nothing the scheduler added.
type fakeStepClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeStepClock) read() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeStepClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// withFakeStepClock installs a fake step clock for the rest of the test. The
// test that calls it must not be parallel, since stepClock is the package's.
func withFakeStepClock(t *testing.T) *fakeStepClock {
	t.Helper()
	clock := &fakeStepClock{now: time.Date(2026, 9, 28, 0, 0, 0, 0, time.UTC)}
	previous := stepClock
	stepClock = clock.read
	t.Cleanup(func() { stepClock = previous })
	return clock
}

// patternConn answers tools/call at once but for every tenth call, which takes
// patternCallTail, and tools/list in patternListDelay but for every tenth,
// which takes patternListTail, and refuses every third tools/list; it counts
// what it answered. Each delay is spent on clock rather than slept.
type patternConn struct {
	clock                  *fakeStepClock
	mu                     sync.Mutex
	calls, lists, answered int
}

func (c *patternConn) call(_ context.Context, method string, _ map[string]any) ([]byte, error) {
	c.mu.Lock()
	var n int
	if method == methodToolsList {
		c.lists++
		n = c.lists
	} else {
		c.calls++
		n = c.calls
	}
	c.mu.Unlock()
	var delay time.Duration
	switch {
	case method == methodToolsList && n%3 == 0:
		return nil, errors.New("refused " + method)
	case method == methodToolsList && n%10 == 0:
		delay = patternListTail
	case method == methodToolsList:
		delay = patternListDelay
	case n%10 == 0:
		delay = patternCallTail
	}
	c.clock.advance(delay)
	c.mu.Lock()
	c.answered++
	c.mu.Unlock()
	return []byte(`{}`), nil
}

func (c *patternConn) close() {}

// answeredCount reports how many calls the connection answered.
func (c *patternConn) answeredCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answered
}

// TestRunStep_EachPercentileFromItsOwnMethod verifies a step's four latency
// figures are each its own method's own percentile, and that the calls it
// counts are the ones that were answered.
//
// tools/call is fast with a slow tenth and tools/list slower with a slower
// tenth, so the median and the tail of each differ and the two methods'
// medians differ too; and a third of the listings are refused, so the calls
// answered are not twice either method's count. Orderings alone cannot tell
// the two tails apart, since a listing's median sits under a call's tail as
// well as under its own, so each figure is also held to the floor only its own
// method's delays give it: a call's tail read from the listings, or a
// listing's from the calls, falls under one of them. The step runs on a fake
// clock the connection advances, so the figures are the delays themselves.
func TestRunStep_EachPercentileFromItsOwnMethod(t *testing.T) {
	r := &runner{progress: progressFunc(false)}
	f := newSeriesFixture(t, []int{1}, 0)
	f.plan.StepDuration = 600 * time.Millisecond
	conn := &patternConn{clock: withFakeStepClock(t)}

	step := r.runStep(t.Context(), stepInput{
		plan: f.plan, call: f.call, conns: []*clientConn{{rpc: conn}},
		sampler: f.sampler, profiler: f.profiler, capacity: 1,
	})

	if got := conn.answeredCount(); step.Calls != got {
		t.Errorf("Calls = %d, want the %d the connection answered", step.Calls, got)
	}
	if step.CallP50Ms >= step.CallP99Ms || step.ListP50Ms >= step.ListP99Ms {
		t.Errorf("call p50 %v p99 %v, list p50 %v p99 %v, want each median under its own tail",
			step.CallP50Ms, step.CallP99Ms, step.ListP50Ms, step.ListP99Ms)
	}
	if step.CallP50Ms >= step.ListP50Ms {
		t.Errorf("call p50 %v against list p50 %v, want the fast method's median under the slow one's", step.CallP50Ms, step.ListP50Ms)
	}
	if step.CallP99Ms < msOf(patternCallTail) || step.ListP99Ms < msOf(patternListTail) || step.CallP99Ms >= step.ListP99Ms {
		t.Errorf("call p99 %v, list p99 %v, want at least %v and %v, the call's tail under the listing's",
			step.CallP99Ms, step.ListP99Ms, msOf(patternCallTail), msOf(patternListTail))
	}
	if step.ListP50Ms < msOf(patternListDelay) {
		t.Errorf("list p50 %v, want at least the %v every answered listing takes", step.ListP50Ms, msOf(patternListDelay))
	}
}

// TestSettle_ReadsEachFigureFromItsOwnSource verifies the settled heap is the
// HeapAlloc the profile listener reports and the settled resident set is the
// kernel's figure for the process, each converted to MiB and neither taken
// for the other.
//
// Both sources are the test's own, holding four MiB of heap and three of
// resident set, which no real process could be asked to hold still.
func TestSettle_ReadsEachFigureFromItsOwnSource(t *testing.T) {
	quickSettle(t)
	heap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "heap profile: 1: 2 [3: 4] @ heap/1048576\n\n# runtime.MemStats\n# HeapAlloc = 4194304\n")
	}))
	t.Cleanup(heap.Close)
	const pid = 13
	fakeProcess(t, pid)(3 * 1024)

	var step SeriesStep
	settle(t.Context(), newSampler(t.Context(), time.Hour, func() []int { return []int{pid} }), newPprofClient(heap.URL), &step)
	if step.SettledHeapMiB != 4 || step.SettledRSSMiB != 3 || len(step.Notes) != 0 {
		t.Errorf("settled heap %v MiB and resident set %v MiB, notes %v, want 4 and 3 and none",
			step.SettledHeapMiB, step.SettledRSSMiB, step.Notes)
	}
}

// TestSettle_NotesWhatItCouldNotRead covers the three ways a settled reading
// is not taken: a cancelled run, a listener that does not answer, and a
// platform or process the resident set cannot be read from. None of them is
// worth losing a step over, so each is a note beside figures that stand on
// their own.
func TestSettle_NotesWhatItCouldNotRead(t *testing.T) {
	quickSettle(t)
	self := os.Getpid()

	t.Run("cancelled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		var step SeriesStep
		settle(ctx, newSampler(ctx, time.Second, func() []int { return []int{self} }), newPprofTestClient(t), &step)
		if step.SettledHeapMiB != 0 || step.SettledRSSMiB != 0 {
			t.Errorf("step %+v claims a reading taken on a cancelled run", step)
		}
		if len(step.Notes) != 1 || !strings.Contains(step.Notes[0], "the run was cancelled") {
			t.Errorf("notes = %v, want one saying the run was cancelled", step.Notes)
		}
	})

	t.Run("listener gone", func(t *testing.T) {
		var step SeriesStep
		settle(t.Context(), newSampler(t.Context(), time.Second, func() []int { return []int{self} }),
			newPprofClient("http://127.0.0.1:1"), &step)
		if step.SettledHeapMiB != 0 {
			t.Errorf("settled heap %v, want nothing from a listener that does not answer", step.SettledHeapMiB)
		}
		// The resident set is read through ps, which a platform without one
		// notes as unavailable in its own words. That note belongs to the
		// platform, not to the listener this case takes away, so it may stand
		// beside the one the case is about and nothing else may.
		var heapNotes int
		for _, note := range step.Notes {
			switch {
			case strings.Contains(note, "settled heap unavailable"):
				heapNotes++
			case strings.Contains(note, "settled resident set unavailable"):
			default:
				t.Errorf("note %q, want only the heap's and, without ps, the resident set's", note)
			}
		}
		if heapNotes != 1 {
			t.Errorf("notes = %v, want exactly one about the heap", step.Notes)
		}
	})

	t.Run("no process to sample", func(t *testing.T) {
		var step SeriesStep
		settle(t.Context(), newSampler(t.Context(), time.Second, func() []int { return nil }), newPprofTestClient(t), &step)
		if step.SettledHeapMiB <= 0 {
			t.Errorf("settled heap %v, want the reading that did answer", step.SettledHeapMiB)
		}
		if len(step.Notes) != 1 || !strings.Contains(step.Notes[0], "settled resident set unavailable") {
			t.Errorf("notes = %v, want one about the resident set", step.Notes)
		}
	})
}

// settleCalls is how many times TestSettle_CancelledWithTheTimerFired_TakesNoReading
// calls settle. When both cases of a select are ready Go picks one uniformly
// at random, so the chance that every call takes the same one is two in 2^64.
const settleCalls = 64

// TestSettle_CancelledWithTheTimerFired_TakesNoReading verifies a cancelled
// run takes no settled reading even when the quiet before it has already
// elapsed (issue 2079).
//
// Both cases of the wait are ready on every call: the run is cancelled before
// it and the wait answers at once. Which one the select takes is the
// runtime's choice, so settle is called often enough for both to occur, and
// either has to leave the step with the cancellation note alone. Taking the
// timer used to go on to the readings: the heap's failed on the cancelled
// context and the resident set, read through no context, was recorded.
func TestSettle_CancelledWithTheTimerFired_TakesNoReading(t *testing.T) {
	previous := settleWait
	settleWait = func(time.Duration) <-chan time.Time {
		fired := make(chan time.Time, 1)
		fired <- time.Now()
		return fired
	}
	t.Cleanup(func() { settleWait = previous })

	var asked atomic.Int64
	heap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		_, _ = io.WriteString(w, "# runtime.MemStats\n# HeapAlloc = 4194304\n")
	}))
	t.Cleanup(heap.Close)
	const pid = 19
	fakeProcess(t, pid)(3 * 1024)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := newSampler(ctx, time.Hour, func() []int { return []int{pid} })
	profiler := newPprofClient(heap.URL)

	var wrong []SeriesStep
	for range settleCalls {
		var step SeriesStep
		settle(ctx, s, profiler, &step)
		if step.SettledHeapMiB != 0 || step.SettledRSSMiB != 0 ||
			len(step.Notes) != 1 || !strings.Contains(step.Notes[0], "the run was cancelled") {
			wrong = append(wrong, step)
		}
	}
	if len(wrong) != 0 {
		t.Errorf("%d of %d calls took a reading or noted something else on a cancelled run, the first %+v",
			len(wrong), settleCalls, wrong[0])
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the listener was asked %d times, want nothing asked of it once the run was cancelled", n)
	}
}

// TestSettle_CancelledDuringTheHeapRead_TakesNoReading verifies a run
// cancelled while the settled heap is being read leaves the resident set
// unread and the step with the cancellation note alone (issue 2079).
//
// The listener is what notices the cancellation: it cancels the run when the
// first collection is asked for and holds the request until the driver gives
// up on it. A resident set the test decides stands behind it, so a read taken
// after the cancellation would show; the resident set is read through no
// context, so nothing but settle asking again would stop it.
func TestSettle_CancelledDuringTheHeapRead_TakesNoReading(t *testing.T) {
	quickSettle(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	heap := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	t.Cleanup(heap.Close)
	const pid = 17
	fakeProcess(t, pid)(3 * 1024)

	var step SeriesStep
	settle(ctx, newSampler(ctx, time.Hour, func() []int { return []int{pid} }), newPprofClient(heap.URL), &step)
	if step.SettledHeapMiB != 0 || step.SettledRSSMiB != 0 {
		t.Errorf("step %+v claims a reading taken after the run was cancelled", step)
	}
	if len(step.Notes) != 1 || !strings.Contains(step.Notes[0], "the run was cancelled") {
		t.Errorf("notes = %v, want one saying the run was cancelled", step.Notes)
	}
}

// TestSettle_CancelledDuringTheResidentSetRead_TakesNoReading verifies a run
// cancelled while the settled resident set is being read records neither
// figure, the heap that was already read included, and leaves the step with
// the cancellation note alone (issue 2079).
//
// The sampler is what notices the cancellation: it cancels the run when it is
// asked which processes to read, and then reads a resident set the test
// decides, so a figure kept from either read would show. fakeProcess puts
// every platform on the Linux path; off Linux the real read goes through ps
// under the run's context and fails there instead, and the heap answered
// before it is the figure both paths used to keep.
func TestSettle_CancelledDuringTheResidentSetRead_TakesNoReading(t *testing.T) {
	quickSettle(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	heap := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "# runtime.MemStats\n# HeapAlloc = 4194304\n")
	}))
	t.Cleanup(heap.Close)
	const pid = 23
	fakeProcess(t, pid)(3 * 1024)

	s := newSampler(ctx, time.Hour, func() []int {
		cancel()
		return []int{pid}
	})
	var step SeriesStep
	settle(ctx, s, newPprofClient(heap.URL), &step)
	if step.SettledHeapMiB != 0 || step.SettledRSSMiB != 0 {
		t.Errorf("step %+v claims a reading kept from a run cancelled during the resident set read", step)
	}
	if len(step.Notes) != 1 || !strings.Contains(step.Notes[0], "the run was cancelled") {
		t.Errorf("notes = %v, want one saying the run was cancelled", step.Notes)
	}
}

// TestRunStep_ListenerGone_NotesWhatItCouldNotRead verifies a step whose
// profile listener does not answer still publishes its load figures, with a
// note per thing it could not read, since the memory and latency of a step
// are worth keeping even when the profiles are not.
func TestRunStep_ListenerGone_NotesWhatItCouldNotRead(t *testing.T) {
	r := &runner{progress: progressFunc(false), profilesDir: t.TempDir()}
	f := newSeriesFixture(t, []int{1}, 0)
	f.profiler = newPprofClient("http://127.0.0.1:1")

	step := r.runStep(t.Context(), stepInput{
		plan: f.plan, call: f.call, conns: []*clientConn{{rpc: &countingConn{}}},
		sampler: f.sampler, profiler: f.profiler, capacity: 1,
	})

	if step.Calls == 0 || step.RSSPeakMiB <= 0 {
		t.Errorf("step %+v lost its load figures", step)
	}
	if step.Goroutines != 0 || step.Profiles != (StepProfiles{}) {
		t.Errorf("step %+v claims what the listener never answered", step)
	}
	joined := strings.Join(step.Notes, "\n")
	for _, want := range []string{"goroutine count unavailable", "cpu profile unavailable", "heap profile unavailable", "settled heap unavailable"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(joined, want) {
				t.Errorf("notes %v do not say %q", step.Notes, want)
			}
		})
	}
}

// TestSeriesSummaries_NameWhatHappened verifies the lines a run prints for
// a step and for a series carry the figures and the stop, with each memory
// figure said to be what it is: the resident set under load, the heap once
// the load stopped.
func TestSeriesSummaries_NameWhatHappened(t *testing.T) {
	step := SeriesStep{
		Clients: 50, RSSMeanMiB: 3000, RSSPeakMiB: 3200, SettledHeapMiB: 6.4, SettledRSSMiB: 2100,
		CPUMsPerCall: 1.25, Calls: 4000,
		CallP50Ms: 12, CallP99Ms: 40, ListP50Ms: 5, ListP99Ms: 9, Goroutines: 120,
	}
	for _, want := range []string{
		"50 credentials", "3000 MiB mean", "3200 MiB peak under load", "settled heap 6.40 MiB",
		"settled rss 2100 MiB", "1.250 ms/call", "4000 calls", "p50 12 ms p99 40 ms", "120 goroutines",
	} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(step.summary(), want) {
				t.Errorf("step summary %q lacks %q", step.summary(), want)
			}
		})
	}
	// A step whose settled reading could not be taken says so rather than
	// printing a zero, which would read as a process holding nothing.
	if got := (SeriesStep{Clients: 1, RSSPeakMiB: 100}).summary(); !strings.Contains(got, "settled heap n/a") {
		t.Errorf("step summary %q, want the settled reading marked as not taken", got)
	}

	complete := SeriesScenario{Steps: []SeriesStep{{}, {}}, StoppedAt: 2}
	if got := complete.summary(3 * time.Second); !strings.Contains(got, "2 steps to 2 credentials") {
		t.Errorf("series summary = %q", got)
	}
	stopped := SeriesScenario{Steps: []SeriesStep{{}}, StoppedAt: 1, StopReason: "stopped at 1 credentials: because"}
	if got := stopped.summary(3 * time.Second); !strings.Contains(got, "1 steps, stopped at 1 credentials: because") {
		t.Errorf("series summary = %q", got)
	}
}

// TestSlopeLine_NamesWhichGrowthEachFigureIs verifies the line a finished
// series prints carries both slopes when both were measured and only the
// resident one otherwise, each named.
//
// A lone figure of so many mebibytes per credential is read as what a
// credential costs, and the resident one is not that. That reading is the
// defect this pass corrects, so the naming is asserted rather than assumed.
func TestSlopeLine_NamesWhichGrowthEachFigureIs(t *testing.T) {
	// Two steps fix a line exactly: the resident set grows 10 MiB per
	// credential, the settled heap 0.5 MiB, which is 512 KiB.
	both := &SeriesScenario{Steps: []SeriesStep{
		{Clients: 1, RSSPeakMiB: 200, SettledHeapMiB: 40.5},
		{Clients: 3, RSSPeakMiB: 220, SettledHeapMiB: 41.5},
	}}
	cases := []struct {
		name string
		s    *SeriesScenario
		want string
	}{
		{
			name: "both measured", s: both,
			want: "load slope 10.00 MiB per credential, tenancy slope 512.0 KiB per credential",
		},
		{
			name: "no settled reading",
			s:    &SeriesScenario{Steps: []SeriesStep{{Clients: 1, RSSPeakMiB: 200}, {Clients: 3, RSSPeakMiB: 220}}},
			want: "load slope 10.00 MiB per credential",
		},
		{
			name: "one step fixes no line",
			s:    &SeriesScenario{Steps: []SeriesStep{{Clients: 1, RSSPeakMiB: 200, SettledHeapMiB: 40.5}}},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.s.slopeLine(); got != tc.want {
				t.Errorf("slopeLine = %q, want %q", got, tc.want)
			}
		})
	}
	if got := both.summary(time.Second); !strings.Contains(got, "tenancy slope") {
		t.Errorf("series summary %q does not carry the slopes", got)
	}
}

// TestRunSeries_Standin_StepsThroughTheCountsAndProfiles drives the whole
// series against the stand-in binary the way measure does: a real process
// started with --pprof-addr and a pool sized to the largest step, three
// counts, profiles on disk under the scenario's directory, and the build
// read off /health.
func TestRunSeries_Standin_StepsThroughTheCountsAndProfiles(t *testing.T) {
	quickSettle(t)
	r := standinRunner(t)
	profiles := t.TempDir()
	r.profilesDir = profiles
	var lines []string
	r.report = func(format string, args ...any) { lines = append(lines, format) }
	plan := seriesPlan(surfaceDynamic, 2, matrixSettings{steps: []int{1, 2, 3}, stepDuration: time.Second})

	series, err := r.runSeries(t.Context(), plan)
	if err != nil {
		t.Fatalf("runSeries: %v", err)
	}
	if series.ID != plan.ID || !reflect.DeepEqual(series.Clients, plan.Steps) || series.StepSeconds != 1 || series.Parallel != 2 {
		t.Errorf("series header %+v does not describe the plan", series)
	}
	// Both are short words from the same plan, and a record naming the surface
	// where the transport belongs is a series nobody ran.
	if series.Transport != transportHTTP || series.Surface != surfaceDynamic {
		t.Errorf("series transport %q and surface %q, want %q and %q", series.Transport, series.Surface, transportHTTP, surfaceDynamic)
	}
	if len(series.Steps) != 3 || series.StoppedAt != 3 || series.Stop != nil {
		t.Fatalf("series %+v, want every step run", series)
	}
	for _, step := range series.Steps {
		t.Run(strconv.Itoa(step.Clients), func(t *testing.T) {
			assertStandinStep(t, step, plan.ID, profiles)
		})
	}
	if r.serverInfo.Version != "standin" {
		t.Errorf("the runner kept server info %+v, want what /health reported", r.serverInfo)
	}
	if len(lines) != 3 {
		t.Errorf("%d lines reported, want one per step", len(lines))
	}
	if series.BudgetMiB != 0 || len(series.Notes) != 1 || !strings.Contains(series.Notes[0], "no memory budget") {
		t.Errorf("a series with no budget must say so: budget %v notes %v", series.BudgetMiB, series.Notes)
	}
}

// assertStandinStep checks one step measured against the stand-in binary: the
// load figures, the settled reading, the pool the driver sized, and the CPU
// profile on disk.
//
// The settled figures are the point of running this against a real process:
// the collection is forced on the far side of a real listener, in the process
// under measurement, rather than in the test's own runtime.
func assertStandinStep(t *testing.T, step SeriesStep, scenarioID, profiles string) {
	t.Helper()
	if step.Calls == 0 || step.RSSPeakMiB <= 0 || step.Goroutines < 1 {
		t.Errorf("step %+v is missing a figure", step)
	}
	if step.SettledHeapMiB <= 0 || step.SettledRSSMiB <= 0 {
		t.Errorf("step %+v took no settled reading from the stand-in", step)
	}
	if step.Pool.Capacity != 3 {
		t.Errorf("pool capacity %d, want the largest step", step.Pool.Capacity)
	}
	if _, err := os.Stat(filepath.Join(profiles, scenarioID, strconv.Itoa(step.Clients)+".cpu.pb.gz")); err != nil {
		t.Errorf("no CPU profile for %d credentials: %v", step.Clients, err)
	}
}

// TestRunSeries_AServerThatNamesNoBuild_KeepsTheOneAlreadyRecorded verifies a
// series against a server whose /health carries no version leaves the build an
// earlier scenario recorded alone.
//
// The record names one build for the whole run, and it is taken from whichever
// scenario could ask: stdio publishes no health document at all, so the point
// scenarios fill it and the series that follow them must not empty it again. A
// record with no build behind its figures is the thing this command exists to
// prevent, and overwriting a good one with an empty answer produces exactly
// that while every number still looks measured.
func TestRunSeries_AServerThatNamesNoBuild_KeepsTheOneAlreadyRecorded(t *testing.T) {
	quickSettle(t)
	t.Setenv("STANDIN_NO_VERSION", "1")
	r := standinRunner(t)
	recorded := ServerInfo{Version: "3.1.0", Commit: "0123456789abcdef"}
	r.serverInfo = recorded
	plan := seriesPlan(surfaceDynamic, 1, matrixSettings{steps: []int{1}, stepDuration: 100 * time.Millisecond})

	if _, err := r.runSeries(t.Context(), plan); err != nil {
		t.Fatalf("runSeries: %v", err)
	}
	if r.serverInfo != recorded {
		t.Errorf("serverInfo = %+v, want the build already recorded, %+v", r.serverInfo, recorded)
	}
}

// TestRunSeries_Refusals covers the ways a series fails before it has
// anything to publish: a surface with no tool call, a binary that cannot
// start, and a stand-in that refuses every cold tools/list so that no step
// completes.
func TestRunSeries_Refusals(t *testing.T) {
	t.Run("unknown surface", func(t *testing.T) {
		r := standinRunner(t)
		plan := seriesPlan("nonsense", 1, matrixSettings{steps: []int{1}, stepDuration: time.Second})
		if _, err := r.runSeries(t.Context(), plan); err == nil {
			t.Error("runSeries accepted a surface with no tool call")
		}
	})
	t.Run("no port to reserve", func(t *testing.T) {
		previous := reservePort
		reservePort = func(context.Context) (net.Listener, error) { return nil, errors.New("no ports") }
		t.Cleanup(func() { reservePort = previous })
		r := standinRunner(t)
		plan := seriesPlan(surfaceDynamic, 1, matrixSettings{steps: []int{1}, stepDuration: time.Second})
		if _, err := r.runSeries(t.Context(), plan); err == nil || !strings.Contains(err.Error(), "reserve a port") {
			t.Errorf("runSeries = %v, want the reservation failure", err)
		}
	})
	t.Run("binary cannot start", func(t *testing.T) {
		r := standinRunner(t)
		r.binary = filepath.Join(t.TempDir(), "absent")
		plan := seriesPlan(surfaceDynamic, 1, matrixSettings{steps: []int{1}, stepDuration: time.Second})
		if _, err := r.runSeries(t.Context(), plan); err == nil || !strings.Contains(err.Error(), "start server") {
			t.Errorf("runSeries = %v, want the exec failure", err)
		}
	})
	t.Run("no step completes", func(t *testing.T) {
		t.Setenv("STANDIN_FAIL", methodToolsList)
		r := standinRunner(t)
		plan := seriesPlan(surfaceDynamic, 1, matrixSettings{steps: []int{1, 2}, stepDuration: time.Second})
		_, err := r.runSeries(t.Context(), plan)
		if err == nil || !strings.Contains(err.Error(), "no step completed") || !strings.Contains(err.Error(), "cold tools/list for client 0") {
			t.Errorf("runSeries = %v, want the refusal naming the failed warm-up", err)
		}
	})
}
