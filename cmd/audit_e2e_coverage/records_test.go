// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil/e2ecalls"
)

// callsFixture names one committed shard directory.
func callsFixture(name string) string {
	return filepath.Join("testdata", "calls", name)
}

// writeFile writes one fixture file, failing the test if it cannot.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// TestReadRuntimes_OneDirectory_OneRuntime verifies the plain layout: a
// directory holding shards is one runtime, named by its run line, with every
// line type folded and the late dispatch joined onto its call.
//
// The fixture directory holds a file that is not a shard, sorted ahead of the
// one that is, because a real shard directory holds whatever else the run
// left there and a scan that stopped at the first file it did not recognize
// would read the directory as holding none.
func TestReadRuntimes_OneDirectory_OneRuntime(t *testing.T) {
	runtimes, err := readRuntimes(callsFixture("ce"))
	if err != nil {
		t.Fatalf("readRuntimes() error = %v", err)
	}
	if len(runtimes) != 1 {
		t.Fatalf("readRuntimes() = %d runtimes, want 1", len(runtimes))
	}
	rt := runtimes[0]
	if rt.key != "community/free" || rt.edition != "community" || rt.tier != edition.Free {
		t.Errorf("runtime = %s (%s, %s), want community/free", rt.key, rt.edition, rt.tier)
	}
	if len(rt.runs) != 1 || len(rt.sessions) != 3 || len(rt.calls) != 7 || len(rt.skips) != 1 || rt.dispatches != 1 {
		t.Errorf("folded %d runs, %d sessions, %d calls, %d skips, %d dispatches; want 1, 3, 7, 1, 1",
			len(rt.runs), len(rt.sessions), len(rt.calls), len(rt.skips), rt.dispatches)
	}
	if rt.lateJoins != 1 {
		t.Errorf("lateJoins = %d, want the one meta call joined from its dispatch line", rt.lateJoins)
	}
	for _, call := range rt.calls {
		if call.TraceID == "t2" && call.Dispatched != "issue.list" {
			t.Errorf("call t2 dispatched = %q after the join, want issue.list", call.Dispatched)
		}
	}
}

// TestReadRuntimes_ParentDirectory_OneRuntimePerChild verifies the layout
// dist/e2e-calls produces: a parent holding no shard, one child per target,
// and a plain file beside those children passed over rather than read as one.
func TestReadRuntimes_ParentDirectory_OneRuntimePerChild(t *testing.T) {
	runtimes, err := readRuntimes(callsFixture("two-runtimes"))
	if err != nil {
		t.Fatalf("readRuntimes() error = %v", err)
	}
	var keys []string
	for _, rt := range runtimes {
		keys = append(keys, rt.key)
	}
	if want := []string{"community/free", "enterprise/ultimate"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("runtimes = %q, want %q", keys, want)
	}
}

// TestReadRuntimes_MixedRunLines_Refused verifies that one directory whose
// run lines name two runtimes is refused with both named, since folding them
// would credit each against the other's catalog.
func TestReadRuntimes_MixedRunLines_Refused(t *testing.T) {
	_, err := readRuntimes(callsFixture("mixed"))
	if err == nil {
		t.Fatal("readRuntimes() accepted a directory naming two runtimes")
	}
	for _, want := range []string{"community/free", "enterprise/ultimate", "one directory per runtime"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not mention %q", err, want)
			}
		})
	}
}

// TestReadRuntimes_EmptyDirectory_Refused verifies that a directory with no
// shard anywhere is refused with the reader's own message, which names the
// variable that turns recording on.
func TestReadRuntimes_EmptyDirectory_Refused(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "child"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_, err := readRuntimes(dir)
	if err == nil || !strings.Contains(err.Error(), e2ecalls.DirEnv) {
		t.Errorf("readRuntimes() error = %v, want the no-shard refusal naming %s", err, e2ecalls.DirEnv)
	}
}

// TestReadRuntimes_MissingDirectory_Refused verifies that a path that does
// not exist, or that is a file, is an error rather than an empty result.
func TestReadRuntimes_MissingDirectory_Refused(t *testing.T) {
	if _, err := readRuntimes(filepath.Join(t.TempDir(), "absent")); err == nil {
		t.Error("readRuntimes() accepted a directory that does not exist")
	}
	file := filepath.Join(t.TempDir(), "calls-x.jsonl")
	writeFile(t, file, "")
	if _, err := readRuntimes(file); err == nil {
		t.Error("readRuntimes() accepted a file in place of a directory")
	}
}

// TestReadRuntimes_BrokenChild_Refused verifies that a child directory whose
// shard cannot be read stops the parent read with that error.
func TestReadRuntimes_BrokenChild_Refused(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "ce")
	if err := os.MkdirAll(child, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(child, "calls-x.jsonl"), "not json\n")
	if _, err := readRuntimes(dir); err == nil || !strings.Contains(err.Error(), "parse") {
		t.Errorf("readRuntimes() error = %v, want the parse failure of the child's shard", err)
	}
}

// TestReadRuntimes_ChildThatCannotBeListed_Refused verifies that a child the
// parent's listing named, and that then cannot be listed itself, refuses the
// whole read with the child's name rather than being passed over as a child
// holding no shard: passing it over would report the runtimes of the other
// children as all there is. The listing is handed in, because nothing a test
// process can write is also something it cannot read.
func TestReadRuntimes_ChildThatCannotBeListed_Refused(t *testing.T) {
	dir := t.TempDir()
	unlistable := filepath.Join(dir, "ee")
	if err := os.MkdirAll(filepath.Join(dir, "ce"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(unlistable, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	refused := errors.New("listing refused")
	t.Cleanup(func() { readDir = os.ReadDir })
	readDir = func(name string) ([]os.DirEntry, error) {
		if name == unlistable {
			return nil, refused
		}
		return os.ReadDir(name)
	}

	_, err := readRuntimes(dir)

	if !errors.Is(err, refused) || !strings.Contains(err.Error(), "read "+unlistable) {
		t.Errorf("readRuntimes() error = %v, want the listing's refusal naming %s", err, unlistable)
	}
}

// TestReadRuntimes_ShardOfSchemaOne_IsRefused verifies that a shard written
// before issue 920 is refused rather than folded under the new reading.
//
// Such a shard's session lines carry no idle flag, and their false
// dispatch_observed said only that no span carrying the dispatch facts
// arrived. Folded as if written now, the tier-pin and minimal sessions of a
// 2026-09-22 run read as sessions whose telemetry never came, and the dynamic
// default row flipped to unobserved on a run nothing was wrong with. The line
// here is that shape, so the refusal is what keeps it out.
func TestReadRuntimes_ShardOfSchemaOne_IsRefused(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "calls-old.jsonl"), strings.Join([]string{
		`{"schema":1,"type":"run","run":{"package":"common","requirement":"any","edition":"community","tier":"free","run_id":"r","status":"started"}}`,
		`{"schema":1,"type":"session","session":{"label":"dynamic-default-full-free","surface":"dynamic","mode":"default","capabilities":"full","transport":"stdio","tools":["gitlab_execute_action","gitlab_find_action"],"dispatch_observed":false}}`,
		"",
	}, "\n"))
	runtimes, err := readRuntimes(dir)
	if err == nil {
		t.Fatalf("readRuntimes() = %d runtimes, want a refusal of the schema 1 shard", len(runtimes))
	}
	if !strings.Contains(err.Error(), "schema 1 is not 2") {
		t.Errorf("readRuntimes() error = %v, want it to name the schema mismatch", err)
	}
}

// TestReadBaselineRuntimes_ShardOfSchemaOne_IsReadWithoutItsSessions verifies
// the one reader that still takes a shard written before issue 920: the
// -baseline directory, whose only instance is the old suite's schema 1 record,
// recorded once by a suite that has since been deleted.
//
// Its calls and its run line are read, since what a baseline is compared on
// is what those calls credited, and version 2 left call lines alone. Its
// session lines are dropped rather than folded, since they are the lines
// version 2 changed the meaning of. The same directory given to -calls is
// refused, which is the other half of the rule.
func TestReadBaselineRuntimes_ShardOfSchemaOne_IsReadWithoutItsSessions(t *testing.T) {
	dir := callsFixture("baseline-ce")

	runtimes, err := readBaselineRuntimes(dir)
	if err != nil {
		t.Fatalf("readBaselineRuntimes() error = %v, want the schema 1 baseline read", err)
	}
	if len(runtimes) != 1 {
		t.Fatalf("readBaselineRuntimes() = %d runtimes, want 1", len(runtimes))
	}
	rt := runtimes[0]
	if rt.key != "community/free" || len(rt.runs) != 1 || len(rt.calls) != 5 || len(rt.sessions) != 0 {
		t.Errorf("baseline = %s with %d runs, %d calls, %d sessions; want community/free with 1, 5, 0",
			rt.key, len(rt.runs), len(rt.calls), len(rt.sessions))
	}

	if _, strictErr := readRuntimes(dir); strictErr == nil || !strings.Contains(strictErr.Error(), "schema 1 is not 2") {
		t.Errorf("readRuntimes() error = %v, want the schema 1 shard refused as -calls input", strictErr)
	}
}

// TestReadRuntimes_DeeperShards_ReadAsOne verifies that shards two levels
// down, with no shard at the first level, are read as one runtime.
func TestReadRuntimes_DeeperShards_ReadAsOne(t *testing.T) {
	dir := t.TempDir()
	deep := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(deep, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(deep, "calls-x.jsonl"), `{"schema":2,"type":"run","run":{"package":"p","requirement":"any","edition":"community","tier":"free","run_id":"r","status":"started"}}`+"\n")
	runtimes, err := readRuntimes(dir)
	if err != nil {
		t.Fatalf("readRuntimes() error = %v", err)
	}
	if len(runtimes) != 1 || runtimes[0].key != "community/free" {
		t.Errorf("readRuntimes() = %d runtimes, want one community/free", len(runtimes))
	}
}

// TestFoldRecords_RunLines_Ruled verifies the run-line rules one by one: no
// run line at all, run lines that never probed, a tier the server does not
// know, and a call whose dispatch line carries no action.
func TestFoldRecords_RunLines_Ruled(t *testing.T) {
	run := func(editionToken, tier, status string) e2ecalls.Record {
		return e2ecalls.Record{Schema: 1, Type: e2ecalls.TypeRun, Run: &e2ecalls.Run{Package: "p", Edition: editionToken, Tier: tier, Status: status}}
	}
	call := e2ecalls.Record{Schema: 1, Type: e2ecalls.TypeCall, Call: &e2ecalls.Call{Test: "T", Action: "a.b", TraceID: "t"}}
	cases := []struct {
		name    string
		records []e2ecalls.Record
		wantErr error
		wantMsg string
		check   func(*testing.T, *runtimeRecords)
	}{
		{name: "no run line", records: []e2ecalls.Record{call}, wantErr: errNoRunLine},
		{name: "refused before probing", records: []e2ecalls.Record{run("", "", e2ecalls.RunRefused)}, wantMsg: "refused before probing"},
		{name: "unknown tier", records: []e2ecalls.Record{run("community", "platinum", e2ecalls.RunStarted)}, wantMsg: "platinum"},
		{
			// Half a runtime is no runtime: an edition with no tier beside it
			// cannot say which catalog the calls were served from.
			name:    "an edition with no tier names no runtime",
			records: []e2ecalls.Record{run("community", "", e2ecalls.RunStarted)},
			wantMsg: "no run line names an edition and a tier",
		},
		{
			name: "a refused run beside a started one takes the started one's runtime",
			records: []e2ecalls.Record{
				run("", "", e2ecalls.RunRefused), run("enterprise", "premium", e2ecalls.RunStarted),
			},
			check: func(t *testing.T, rt *runtimeRecords) {
				t.Helper()
				if rt.key != "enterprise/premium" || rt.tier != edition.Premium {
					t.Errorf("runtime = %s, want enterprise/premium", rt.key)
				}
			},
		},
		{
			name: "a dispatch line without an action does not join",
			records: []e2ecalls.Record{
				run("community", "free", e2ecalls.RunStarted), call,
				{Schema: 1, Type: e2ecalls.TypeDispatch, Dispatch: &e2ecalls.Dispatch{TraceID: "t", Tool: "x"}},
			},
			check: func(t *testing.T, rt *runtimeRecords) {
				t.Helper()
				if rt.calls[0].Dispatched != "" || rt.lateJoins != 0 || rt.dispatches != 1 {
					t.Errorf("dispatched = %q, lateJoins = %d, dispatches = %d; want no join", rt.calls[0].Dispatched, rt.lateJoins, rt.dispatches)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt, err := foldRecords(tc.records)
			switch {
			case tc.wantErr != nil:
				if !errors.Is(err, tc.wantErr) {
					t.Errorf("foldRecords() error = %v, want %v", err, tc.wantErr)
				}
			case tc.wantMsg != "":
				if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
					t.Errorf("foldRecords() error = %v, want one mentioning %q", err, tc.wantMsg)
				}
			default:
				if err != nil {
					t.Fatalf("foldRecords() error = %v", err)
				}
				tc.check(t, rt)
			}
		})
	}
}

// TestFoldRecords_CallAlreadyDispatched_KeepsItsAction verifies the one call
// the late join leaves alone although a dispatch line matches its trace: the
// harness joined it with the span already, so a dispatch line naming another
// action is a second record of one event and does not overwrite what the call
// carries, nor count as a join.
func TestFoldRecords_CallAlreadyDispatched_KeepsItsAction(t *testing.T) {
	rt, err := foldRecords([]e2ecalls.Record{
		{Schema: 1, Type: e2ecalls.TypeRun, Run: &e2ecalls.Run{Package: "p", Edition: "community", Tier: "free", Status: e2ecalls.RunStarted}},
		{Schema: 1, Type: e2ecalls.TypeCall, Call: &e2ecalls.Call{Test: "T", Action: "a.b", Dispatched: "a.b", TraceID: "t"}},
		{Schema: 1, Type: e2ecalls.TypeDispatch, Dispatch: &e2ecalls.Dispatch{TraceID: "t", Action: "a.c"}},
	})
	if err != nil {
		t.Fatalf("foldRecords() error = %v", err)
	}

	if rt.calls[0].Dispatched != "a.b" || rt.lateJoins != 0 {
		t.Errorf("dispatched = %q, lateJoins = %d; want the call's own a.b and no join", rt.calls[0].Dispatched, rt.lateJoins)
	}
}

// TestFoldRecords_LinesTheReaderCannotPlace verifies the two shapes a shard
// can hold that name nothing: a run line with no package, whose calls are
// then placed in none, and a line type this reader has no case for, which is
// passed over rather than refused.
//
// The second is what lets the harness start writing a new kind of line
// without the audit refusing every shard until it is taught to read it.
func TestFoldRecords_LinesTheReaderCannotPlace(t *testing.T) {
	call := &e2ecalls.Call{Test: "T", Action: "a.b", TraceID: "t"}
	rt, err := foldRecords([]e2ecalls.Record{
		{Schema: 1, Type: e2ecalls.TypeRun, Run: &e2ecalls.Run{Edition: "community", Tier: "free", Status: e2ecalls.RunStarted}},
		{Schema: 1, Type: e2ecalls.TypeCall, Call: call},
		{Schema: 1, Type: "annotation"},
	})
	if err != nil {
		t.Fatalf("foldRecords() error = %v", err)
	}

	if len(rt.packages) != 0 {
		t.Errorf("packages = %v, want none: the run line names no package to place the call in", rt.packages)
	}
	if len(rt.calls) != 1 || len(rt.sessions) != 0 || len(rt.skips) != 0 || rt.dispatches != 0 {
		t.Errorf("folded %d calls, %d sessions, %d skips and %d dispatches; want only the call",
			len(rt.calls), len(rt.sessions), len(rt.skips), rt.dispatches)
	}
}

// TestMatchesRuntime_Selectors_Matched verifies the two shorthands and the literal
// key: ce is any community runtime, ee is a licensed enterprise one, an
// unlicensed enterprise image is neither, and a key matches itself.
func TestMatchesRuntime_Selectors_Matched(t *testing.T) {
	cases := []struct {
		name     string
		key      string
		selector string
		want     bool
	}{
		{name: "ce matches community", key: "community/free", selector: "ce", want: true},
		{name: "ce does not match enterprise", key: "enterprise/free", selector: "ce", want: false},
		{name: "ee matches ultimate", key: "enterprise/ultimate", selector: "ee", want: true},
		{name: "ee matches premium", key: "enterprise/premium", selector: "ee", want: true},
		{name: "ee does not match an unlicensed image", key: "enterprise/free", selector: "ee", want: false},
		// A community build run with a paid tier pinned by a setting serves a
		// catalog its instance cannot back, and is no licensed runtime.
		{name: "ee does not match a community build at a paid tier", key: "community/premium", selector: "ee", want: false},
		{name: "ee does not match community", key: "community/free", selector: "ee", want: false},
		{name: "ee-free matches an enterprise build without a license", key: "enterprise/free", selector: "ee-free", want: true},
		{name: "ee-free does not match a licensed one", key: "enterprise/premium", selector: "ee-free", want: false},
		{name: "ee-free does not match community", key: "community/free", selector: "ee-free", want: false},
		{name: "ee-free does not match a tier the server cannot parse", key: "enterprise/platinum", selector: "ee-free", want: false},
		{name: "a key matches itself", key: "enterprise/free", selector: "enterprise/free", want: true},
		{name: "selectors are trimmed and case-insensitive", key: "community/free", selector: " CE ", want: true},
		{name: "a key without a slash matches nothing", key: "community", selector: "ce", want: false},
		{name: "ee does not match a tier the server cannot parse", key: "enterprise/platinum", selector: "ee", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesRuntime(tc.key, tc.selector); got != tc.want {
				t.Errorf("matchesRuntime(%q, %q) = %t, want %t", tc.key, tc.selector, got, tc.want)
			}
		})
	}
}

// TestSelectRuntimes_Selectors_KeepMatches verifies that selectors filter the
// runtimes and that no selector keeps them all.
func TestSelectRuntimes_Selectors_KeepMatches(t *testing.T) {
	runtimes := []*runtimeRecords{{key: "community/free"}, {key: "enterprise/ultimate"}, {key: "enterprise/free"}}
	cases := []struct {
		name      string
		selectors []string
		want      []string
	}{
		{name: "none keeps all", selectors: nil, want: []string{"community/free", "enterprise/ultimate", "enterprise/free"}},
		{name: "ce", selectors: []string{"ce"}, want: []string{"community/free"}},
		{name: "ce and ee", selectors: splitSelectors("ce, ee,,"), want: []string{"community/free", "enterprise/ultimate"}},
		{name: "nothing matches", selectors: []string{"gitlab.com"}, want: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, rt := range selectRuntimes(runtimes, tc.selectors) {
				got = append(got, rt.key)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("selectRuntimes() = %q, want %q", got, tc.want)
			}
		})
	}
}
