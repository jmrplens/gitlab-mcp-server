// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// inventory_test.go covers reading the recorder's shards and folding them into
// the committed artifact.
//
// The properties under test are the ones the artifact is worth nothing
// without: two runs over the same tree produce the same bytes, an endpoint
// reached by several calls is one row carrying the union of their parameter
// names, and a directory with no shards in it is an error rather than an empty
// inventory that would erase the committed one.
package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/requestinventory"
)

// writeShard writes one shard file holding the given lines.
func writeShard(t *testing.T, dir, name string, lines ...string) {
	t.Helper()
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", name, err)
	}
}

// TestReadShards_TwoShards_ReadsEveryLine verifies that the merge sees every
// process's recording, since one test binary writes one shard and a suite runs
// a hundred and seventy-six of them.
func TestReadShards_TwoShards_ReadsEveryLine(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl",
		`{"package":"internal/tools/issues","test":"TestList","kind":"rest","method":"GET","path":"/projects/:id/issues"}`,
		"",
		`{"package":"internal/tools/issues","test":"TestGet","kind":"rest","method":"GET","path":"/projects/:id/issues/:iid"}`)
	writeShard(t, dir, "requests-2.jsonl",
		`{"package":"internal/tools/tags","test":"TestList","kind":"rest","method":"GET","path":"/projects/:id/repository/tags"}`)
	writeShard(t, dir, "notes.txt", "not a shard")
	if err := os.Mkdir(filepath.Join(dir, "nested.jsonl"), 0o750); err != nil {
		t.Fatalf("Mkdir error = %v", err)
	}

	recorded, err := readShards(dir)
	if err != nil {
		t.Fatalf("readShards error = %v", err)
	}
	if len(recorded.records) != 3 {
		t.Fatalf("read %d record(s), want 3: %+v", len(recorded.records), recorded.records)
	}
	if recorded.written.IsZero() {
		t.Error("the recording carries no write time, so a check cannot say which run it is comparing against")
	}
}

// TestReadShards_TwoShards_CarriesTheLatestWriteTime verifies that the
// recording reports when it was made and takes the newest shard's time, since
// the shards of one run are written as each test process reaches its first
// request and the run ends with the last of them.
//
// The newest shard is the one read first, which is the order that matters:
// ReadDir walks the directory by name, so a rule that kept the last time it
// saw would pass on shards that happen to be written in order and report a
// run as older than it was on any other arrangement.
func TestReadShards_TwoShards_CarriesTheLatestWriteTime(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl", sampleRecord)
	writeShard(t, dir, "requests-2.jsonl", sampleRecord)
	newer := time.Now().Add(-time.Hour)
	older := newer.Add(-time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "requests-1.jsonl"), newer, newer); err != nil {
		t.Fatalf("Chtimes error = %v", err)
	}
	if err := os.Chtimes(filepath.Join(dir, "requests-2.jsonl"), older, older); err != nil {
		t.Fatalf("Chtimes error = %v", err)
	}
	// The expectation is what the filesystem stored, not what Chtimes was
	// asked for. time.Now carries nanoseconds and a filesystem need not: NTFS
	// keeps 100 ns and several keep a whole second, so comparing against the
	// requested value asserts the host's timestamp granularity rather than
	// this function's rule. The hour between the two shards is what makes the
	// ordering unambiguous, and it survives any rounding.
	stored, err := os.Stat(filepath.Join(dir, "requests-1.jsonl"))
	if err != nil {
		t.Fatalf("Stat error = %v", err)
	}
	want := stored.ModTime()

	recorded, err := readShards(dir)
	if err != nil {
		t.Fatalf("readShards error = %v", err)
	}
	if !recorded.written.Equal(want) {
		t.Errorf("written = %v, want the newest shard's time %v", recorded.written, want)
	}
}

// TestReadShards_ShardThatCannotBeDescribed_StillMerges verifies that an entry
// whose metadata cannot be read costs the write time and nothing else: the
// records it holds are the artifact, and a recording with no time on it says
// so rather than refusing to merge.
func TestReadShards_ShardThatCannotBeDescribed_StillMerges(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl", sampleRecord)
	original := shardInfo
	shardInfo = func(os.DirEntry) (os.FileInfo, error) { return nil, errors.New("vanished") }
	t.Cleanup(func() { shardInfo = original })

	recorded, err := readShards(dir)
	if err != nil {
		t.Fatalf("readShards error = %v", err)
	}
	if len(recorded.records) != 1 {
		t.Fatalf("read %d record(s), want 1", len(recorded.records))
	}
	if !recorded.written.IsZero() {
		t.Errorf("written = %v, want the zero time when no shard could be described", recorded.written)
	}
}

// TestReadShards_ShardHoldingNoRequest_IsAnError verifies that a shard with no
// record in it stops the merge instead of contributing nothing to it.
//
// The recorder opens a shard lazily, inside the write of its first line, so a
// test process that issues no request leaves no file: an empty one cannot mean
// "this package was silent", only that the process died between the create and
// the write. Merging it would publish an inventory missing one package's
// requests and say nothing about the loss, which is the exact failure this
// command refuses for a whole recording and must refuse for one shard of it.
//
// Both spellings of empty are covered because they arrive differently: a
// zero-byte file is what an interrupted create leaves, and a blank line is what
// a writer that flushed a newline and nothing else leaves. A line of whitespace
// alone is the same blank line, since the reader trims before it decides. The
// refusal names the shard and the directory as two values, and both are
// asserted in their places so the two cannot be exchanged unnoticed.
func TestReadShards_ShardHoldingNoRequest_IsAnError(t *testing.T) {
	tests := []struct {
		name  string
		write func(t *testing.T, dir string)
	}{
		{
			name: "a zero-byte shard",
			write: func(t *testing.T, dir string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, "requests-2.jsonl"), nil, 0o600); err != nil {
					t.Fatalf("WriteFile error = %v", err)
				}
			},
		},
		{
			name: "a shard holding only a blank line",
			write: func(t *testing.T, dir string) {
				t.Helper()
				writeShard(t, dir, "requests-2.jsonl")
			},
		},
		{
			name: "a shard holding only whitespace",
			write: func(t *testing.T, dir string) {
				t.Helper()
				writeShard(t, dir, "requests-2.jsonl", " \t ")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeShard(t, dir, "requests-1.jsonl", sampleRecord)
			tt.write(t, dir)

			_, err := readShards(dir)
			if err == nil {
				t.Fatal("readShards error = nil, want a refusal naming the empty shard")
			}
			if want := fmt.Sprintf("shard requests-2.jsonl in %s holds no request", dir); !strings.Contains(err.Error(), want) {
				t.Errorf("error = %q, want it to contain %q", err, want)
			}
			if !strings.Contains(err.Error(), "make record-request-inventory") {
				t.Errorf("error = %q, want it to name the target that records again", err)
			}
		})
	}
}

// TestReadShards_NothingRecorded_IsAnError verifies the mistake that would
// otherwise be invisible: a merge run without a recorded suite behind it would
// write an empty inventory and report the whole artifact as a change.
//
// A shard directory that is not there says the same thing as an empty one and
// names the target that would fill it, because nothing but a recorded run
// creates that directory: a checkout running the gate before recording
// anything is the ordinary way to arrive here, and it used to be answered with
// a bare "no such file or directory".
//
// A path that is a file is its own answer, and it is asserted whole: on Unix
// the listing's own error already reads "not a directory", so a looser
// expectation would pass with the check that names the misconfiguration gone.
func TestReadShards_NothingRecorded_IsAnError(t *testing.T) {
	nothingRecorded := func(dir string) string {
		return "no .jsonl shard in " + dir + ": nothing has recorded a run here. `make record-request-inventory` records one"
	}
	tests := []struct {
		name string
		dir  func(t *testing.T) string
		want func(dir string) string
	}{
		{
			name: "a directory that is not there",
			dir:  func(t *testing.T) string { t.Helper(); return filepath.Join(t.TempDir(), "absent") },
			want: nothingRecorded,
		},
		{
			name: "a directory holding no shard",
			dir:  func(t *testing.T) string { t.Helper(); return t.TempDir() },
			want: nothingRecorded,
		},
		{
			name: "a shard directory that is not a directory",
			dir: func(t *testing.T) string {
				t.Helper()
				path := filepath.Join(t.TempDir(), "file")
				if err := os.WriteFile(path, nil, 0o600); err != nil {
					t.Fatalf("WriteFile error = %v", err)
				}
				return path
			},
			want: func(dir string) string { return "read shard directory: " + dir + " is not a directory" },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := tt.dir(t)
			_, err := readShards(dir)
			if err == nil {
				t.Fatal("readShards succeeded, want an error")
			}
			if want := tt.want(dir); !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error = %q, want it to begin %q", err, want)
			}
		})
	}
}

// TestReadShards_ADirectoryThatCannotBeRead_IsItsOwnRefusal verifies the third
// answer readShards can give, and that it reads as neither of the other two.
//
// A path that is there, is a directory, and still will not be listed is not
// "you pointed this at a file" and not "nothing has recorded a run", and the
// three are fixed by three different things. No test can arrange the permission
// or the resource limit that produces it, since the suite runs as root both in
// CI and on the builder and root is exempt from the first, so the listing is
// replaced for the duration.
func TestReadShards_ADirectoryThatCannotBeRead_IsItsOwnRefusal(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl", sampleRecord)
	original := readDirEntries
	readDirEntries = func(string) ([]os.DirEntry, error) { return nil, errors.New("too many open files") }
	t.Cleanup(func() { readDirEntries = original })

	_, err := readShards(dir)

	if err == nil {
		t.Fatal("readShards error = nil, want the directory reported unreadable")
	}
	if !strings.Contains(err.Error(), "read shard directory: too many open files") {
		t.Errorf("error = %q, want it to carry the listing failure", err)
	}
	for _, other := range []string{"is not a directory", "nothing has recorded a run here"} {
		t.Run(other, func(t *testing.T) {
			if strings.Contains(err.Error(), other) {
				t.Errorf("error = %q, want it not to read as %q", err, other)
			}
		})
	}
}

// TestReadShard_RecordFields_AreReadFromTheNamesTheRecorderWrites verifies the
// contract this type repeats rather than shares: internal/testutil writes these
// JSON names and this struct reads them, so a name decoded into the wrong field
// is a straight-line assignment neither gate can see and the artifact would
// publish a body under `query` with every test still green. Every value in the
// fixture is distinct so no two fields can agree by accident.
func TestReadShard_RecordFields_AreReadFromTheNamesTheRecorderWrites(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl", `{"package":"internal/tools/epics","test":"TestEpicCreate","kind":"graphql",`+
		`"method":"POST","path":"/api/graphql","query":["query_name"],"body":["body_name"],"members":["member_name"],`+
		`"operation":"mutation createEpic","variables":["variable_name"],"identifiers":{":group_id":2}}`)

	recorded, err := readShards(dir)
	if err != nil {
		t.Fatalf("readShards error = %v", err)
	}

	if len(recorded.records) != 1 {
		t.Fatalf("read %d record(s), want 1: %+v", len(recorded.records), recorded.records)
	}
	want := shardRecord{
		Package:     "internal/tools/epics",
		Test:        "TestEpicCreate",
		Kind:        requestinventory.KindGraphQL,
		Method:      http.MethodPost,
		Path:        "/api/graphql",
		Query:       []string{"query_name"},
		Body:        []string{"body_name"},
		Members:     []string{"member_name"},
		Operation:   "mutation createEpic",
		Variables:   []string{"variable_name"},
		Identifiers: map[string]int{":group_id": 2},
	}
	if !reflect.DeepEqual(recorded.records[0], want) {
		t.Errorf("record = %+v, want %+v", recorded.records[0], want)
	}
}

// TestReadShard_UnreadableShard_NamesTheFailure verifies that a shard the
// merge cannot read stops it, rather than producing an inventory missing
// whatever that shard held.
func TestReadShard_UnreadableShard_NamesTheFailure(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "broken.jsonl")); err != nil {
		t.Fatalf("Symlink error = %v", err)
	}

	_, err := readShards(dir)

	if err == nil || !strings.Contains(err.Error(), "open shard") {
		t.Fatalf("readShards error = %v, want an open failure", err)
	}
}

// TestReadShard_MalformedLine_NamesFileAndLine verifies that a corrupt shard
// is reported precisely enough to find, since the merge reads a hundred and
// seventy-six of them.
//
// The blank line ahead of the corrupt one is counted: the number is where an
// editor opens the file, not how many records came before, and the two differ
// exactly when a shard carries a blank line.
func TestReadShard_MalformedLine_NamesFileAndLine(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl",
		`{"package":"internal/tools/issues","kind":"rest","method":"GET","path":"/projects"}`,
		"",
		`{"package":`)

	_, err := readShards(dir)

	if err == nil {
		t.Fatal("readShards succeeded, want an error")
	}
	if want := fmt.Sprintf("parse %s line 3: ", filepath.Join(dir, "requests-1.jsonl")); !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error = %q, want it to begin %q", err, want)
	}
}

// TestReadShard_OverlongLine_IsReported verifies that a line too long to read
// stops the merge, because a line silently dropped for its length would look
// exactly like a request nobody makes.
func TestReadShard_OverlongLine_IsReported(t *testing.T) {
	dir := t.TempDir()
	writeShard(t, dir, "requests-1.jsonl", `{"path":"/`+strings.Repeat("x", maxShardLine)+`"}`)

	_, err := readShards(dir)

	if !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("readShards error = %v, want the scanner's refusal of an overlong line", err)
	}
	if want := fmt.Sprintf("read %s: ", filepath.Join(dir, "requests-1.jsonl")); !strings.HasPrefix(err.Error(), want) {
		t.Errorf("error = %q, want it to begin %q", err, want)
	}
}

// TestReadShard_LineLongerThanTheScannerDefault_IsRead verifies that the bound
// a line is read under is maxShardLine and not bufio's default of 64 KiB. Every
// other line in these tests is short and the overlong one is refused under
// either bound, so without this the call that raises the bound could go and
// nothing would say so.
func TestReadShard_LineLongerThanTheScannerDefault_IsRead(t *testing.T) {
	dir := t.TempDir()
	long := "/" + strings.Repeat("x", 2*bufio.MaxScanTokenSize)
	writeShard(t, dir, "requests-1.jsonl", `{"package":"internal/tools/issues","kind":"rest","method":"GET","path":"`+long+`"}`)

	recorded, err := readShards(dir)
	if err != nil {
		t.Fatalf("readShards error = %v, want a line under maxShardLine read", err)
	}
	if len(recorded.records) != 1 || recorded.records[0].Path != long {
		t.Errorf("read %d record(s), want the one carrying the %d-byte path", len(recorded.records), len(long))
	}
}

// TestMerge_SameEndpoint_IsOneRowWithTheUnionOfParameters verifies what a row
// means: an endpoint a package calls, carrying every parameter name that
// package was seen to send it. Two calls differing only in an optional filter
// are the same endpoint, and the union is the answer to what this server can
// send it.
func TestMerge_SameEndpoint_IsOneRowWithTheUnionOfParameters(t *testing.T) {
	rows := merge([]shardRecord{
		{Package: "internal/tools/issues", Test: "TestList", Kind: "rest", Method: "GET", Path: "/projects/:id/issues", Query: []string{"state"}},
		{Package: "internal/tools/issues", Test: "TestListPaged", Kind: "rest", Method: "GET", Path: "/projects/:id/issues", Query: []string{"per_page", "state"}},
		{Package: "internal/tools/issues", Test: "TestCreate", Kind: "rest", Method: "POST", Path: "/projects/:id/issues"},
	})

	if len(rows) != 2 {
		t.Fatalf("merged into %d row(s), want 2: %+v", len(rows), rows)
	}
	if rows[0].Method != http.MethodGet || !slices.Equal(rows[0].Query, []string{"per_page", "state"}) {
		t.Errorf("first row = %+v, want the GET carrying [per_page state]", rows[0])
	}
	if rows[1].Query != nil {
		t.Errorf("the POST carries %v, want no query names", rows[1].Query)
	}
}

// TestMerge_ARecord_LandsEveryFieldOnItsOwnRowField verifies that the fold
// carries each recorded field to the field of the row that means it, and that
// the test name is the one thing it drops.
//
// None of that is a branch, so neither gate can be wrong about it, and the
// other merge tests here fill one name list at a time: with only a query, a row
// publishing the body names under `variables` reads exactly like a correct one.
// Every value below is distinct for the same reason.
func TestMerge_ARecord_LandsEveryFieldOnItsOwnRowField(t *testing.T) {
	rows := merge([]shardRecord{{
		Package:     "internal/tools/epics",
		Test:        "TestEpicCreate",
		Kind:        requestinventory.KindGraphQL,
		Method:      http.MethodPost,
		Path:        "/api/graphql",
		Query:       []string{"query_name"},
		Body:        []string{"body_name"},
		Members:     []string{"member_name"},
		Operation:   "mutation createEpic",
		Variables:   []string{"variable_name"},
		Identifiers: map[string]int{":group_id": 2},
	}})

	if len(rows) != 1 {
		t.Fatalf("merged into %d row(s), want 1: %+v", len(rows), rows)
	}
	want := row{
		Package:     "internal/tools/epics",
		Kind:        requestinventory.KindGraphQL,
		Method:      http.MethodPost,
		Path:        "/api/graphql",
		Query:       []string{"query_name"},
		Body:        []string{"body_name"},
		Members:     []string{"member_name"},
		Operation:   "mutation createEpic",
		Variables:   []string{"variable_name"},
		Identifiers: map[string]int{":group_id": 2},
	}
	if !reflect.DeepEqual(rows[0], want) {
		t.Errorf("row = %+v, want %+v", rows[0], want)
	}
}

// TestMerge_IdentifierCounts_TakeTheHighestLine verifies how the running count
// each recorded line carries becomes the row's answer.
//
// The recorder writes a new line whenever a placeholder is seen with one more
// distinct value, so a row's lines carry 1, then 2, then 3, and the total is
// the highest rather than the sum: adding them would count every earlier value
// again on every later line, and a row reached with three projects would report
// six. A placeholder only one line mentions keeps its own count, which is what
// lets two paths of one row disagree about how far the fixtures reached.
func TestMerge_IdentifierCounts_TakeTheHighestLine(t *testing.T) {
	rows := merge([]shardRecord{
		{Package: "internal/tools/issues", Kind: "rest", Method: "GET", Path: "/projects/:project_id/issues/:issue_id", Identifiers: map[string]int{":project_id": 1, ":issue_id": 1}},
		{Package: "internal/tools/issues", Kind: "rest", Method: "GET", Path: "/projects/:project_id/issues/:issue_id", Identifiers: map[string]int{":project_id": 1, ":issue_id": 2}},
		{Package: "internal/tools/issues", Kind: "rest", Method: "GET", Path: "/projects/:project_id/issues/:issue_id", Identifiers: map[string]int{":project_id": 1, ":issue_id": 3}},
	})

	if len(rows) != 1 {
		t.Fatalf("merged into %d row(s), want 1: %+v", len(rows), rows)
	}
	want := map[string]int{":project_id": 1, ":issue_id": 3}
	if !maps.Equal(rows[0].Identifiers, want) {
		t.Errorf("identifiers = %v, want %v", rows[0].Identifiers, want)
	}
}

// TestMerge_ARowWithNoIdentifierCount_CarriesNone verifies that a row recorded
// before the counts existed, or one whose path has no placeholder, leaves the
// field out rather than writing an empty object into the artifact.
func TestMerge_ARowWithNoIdentifierCount_CarriesNone(t *testing.T) {
	rows := merge([]shardRecord{
		{Package: "internal/tools/projects", Kind: "rest", Method: "GET", Path: "/projects"},
	})

	if len(rows) != 1 {
		t.Fatalf("merged into %d row(s), want 1: %+v", len(rows), rows)
	}
	if rows[0].Identifiers != nil {
		t.Errorf("identifiers = %v, want nil", rows[0].Identifiers)
	}
}

// TestMerge_GraphQL_KeepsOperationsApart verifies that two documents posted to
// the one GraphQL endpoint are two rows, since the path says nothing about
// either of them.
func TestMerge_GraphQL_KeepsOperationsApart(t *testing.T) {
	rows := merge([]shardRecord{
		{Package: "internal/tools/epics", Kind: "graphql", Method: "POST", Path: "/graphql", Operation: "query group", Variables: []string{"fullPath"}},
		{Package: "internal/tools/epics", Kind: "graphql", Method: "POST", Path: "/graphql", Operation: "mutation epicSetSubscription", Variables: []string{"id"}},
	})

	if len(rows) != 2 {
		t.Fatalf("merged into %d row(s), want 2: %+v", len(rows), rows)
	}
	if rows[0].Operation != "mutation epicSetSubscription" || rows[1].Operation != "query group" {
		t.Errorf("rows = %+v, want them ordered by operation", rows)
	}
}

// TestMerge_Rows_AreTotallyOrdered verifies the property the whole artifact
// rests on: the order does not depend on the order the shards were read in, so
// two runs over the same tree write the same bytes.
func TestMerge_Rows_AreTotallyOrdered(t *testing.T) {
	records := []shardRecord{
		{Package: "internal/tools/tags", Kind: "rest", Method: "GET", Path: "/projects/:id/repository/tags"},
		{Package: "internal/tools/issues", Kind: "rest", Method: "POST", Path: "/projects/:id/issues"},
		{Package: "internal/tools/issues", Kind: "rest", Method: "GET", Path: "/projects/:id/issues"},
		{Package: "internal/tools/issues", Kind: "graphql", Method: "POST", Path: "/graphql", Operation: "query project"},
	}

	forward := merge(records)
	slices.Reverse(records)
	backward := merge(records)

	if string(render(forward)) != string(render(backward)) {
		t.Fatalf("merge depends on the order it read the shards in:\n%+v\n%+v", forward, backward)
	}
	want := []string{"/graphql", "/projects/:id/issues", "/projects/:id/issues", "/projects/:id/repository/tags"}
	for i, got := range forward {
		if got.Path != want[i] {
			t.Errorf("row %d path = %q, want %q", i, got.Path, want[i])
		}
	}
	// sort.Slice needs a strict ordering, and a row that sorts before itself
	// is the one way this comparison could make the output depend on the
	// algorithm rather than on the rows.
	if less(forward[0], forward[0]) {
		t.Error("a row sorts before itself")
	}
}

// TestLess_KeyFields_DecideInPriorityOrder verifies which field of the key
// settles the order when an earlier one and a later one disagree.
//
// The priority is not a detail that only the comparator knows about: it is the
// order the committed artifact's rows are written in, and two fields exchanged
// leaves the order just as total and just as reproducible, so the test above
// would still pass while the next recording rewrote the whole file. Each case
// makes the earlier field ask for one order and the later field for the other,
// and asserts the earlier wins and that the comparison is strict both ways.
func TestLess_KeyFields_DecideInPriorityOrder(t *testing.T) {
	tests := []struct {
		name   string
		first  row
		second row
	}{
		{
			name:   "the package decides before the path",
			first:  row{Package: "internal/tools/aaa", Path: "/zzz"},
			second: row{Package: "internal/tools/zzz", Path: "/aaa"},
		},
		{
			name:   "the path decides before the method",
			first:  row{Package: "internal/tools/issues", Path: "/aaa", Method: http.MethodPost},
			second: row{Package: "internal/tools/issues", Path: "/zzz", Method: http.MethodGet},
		},
		{
			name:   "the method decides before the operation",
			first:  row{Package: "internal/tools/issues", Path: "/graphql", Method: http.MethodGet, Operation: "query zzz"},
			second: row{Package: "internal/tools/issues", Path: "/graphql", Method: http.MethodPost, Operation: "query aaa"},
		},
		{
			name:   "the operation decides before the kind",
			first:  row{Package: "internal/tools/issues", Path: "/graphql", Method: http.MethodPost, Operation: "mutation aaa", Kind: "zzz"},
			second: row{Package: "internal/tools/issues", Path: "/graphql", Method: http.MethodPost, Operation: "query zzz", Kind: "aaa"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !less(tt.first, tt.second) {
				t.Errorf("less(%+v, %+v) = false, want the first row to sort first", tt.first, tt.second)
			}
			if less(tt.second, tt.first) {
				t.Errorf("less(%+v, %+v) = true, want the order to be strict", tt.second, tt.first)
			}
		})
	}
}

// TestDifferences_StaleArtifact_NamesTheRequestsThatMoved verifies what a
// stale-artifact failure is worth: the point of committing the inventory is
// that a handler calling a different endpoint stops being invisible, and a
// gate answering "the file changed" would hand that back.
//
// The whole report is compared rather than searched, because every part of it
// is something a reader acts on: the two headings differ only in which way
// round one comparison was run, so a line under the wrong one says the opposite
// of what happened, and a line that gained or lost a part names a request that
// was never made. Each part of a line is here both present and absent, and one
// pair of rows differs in nothing but the package, since a request that moved
// between packages is a change a line without its package could not show. The
// unchanged row is the one case where the membership test says yes.
func TestDifferences_StaleArtifact_NamesTheRequestsThatMoved(t *testing.T) {
	committed := render([]row{
		{Package: "internal/tools/tags", Kind: requestinventory.KindREST, Method: http.MethodGet, Path: "/projects/:id/repository/tags"},
		{Package: "internal/tools/milestones", Kind: requestinventory.KindREST, Method: http.MethodGet, Path: "/projects/:id/repository/branches"},
		{Package: "internal/tools/issues", Kind: requestinventory.KindREST, Method: http.MethodPut, Path: "/projects/:id/issues/:issue_id", Query: []string{"confidential"}, Body: []string{"assignee_ids"}},
	})
	now := []row{
		{Package: "internal/tools/issues", Kind: requestinventory.KindREST, Method: http.MethodGet, Path: "/projects/:id/issues", Query: []string{"per_page", "state"}},
		{Package: "internal/tools/issues", Kind: requestinventory.KindREST, Method: http.MethodPost, Path: "/projects/:id/issues", Body: []string{"description", "title"}},
		{Package: "internal/tools/epics", Kind: requestinventory.KindGraphQL, Method: http.MethodPost, Path: "/api/graphql", Operation: "query group", Variables: []string{"fullPath", "iid"}},
		{Package: "internal/tools/branches", Kind: requestinventory.KindREST, Method: http.MethodGet, Path: "/projects/:id/repository/branches"},
		{Package: "internal/tools/commits", Kind: requestinventory.KindREST, Method: http.MethodPost, Path: "/projects/:id/repository/commits", Body: []string{"actions"}, Members: []string{"actions[][action]", "actions[][file_path]"}},
		{Package: "internal/tools/tags", Kind: requestinventory.KindREST, Method: http.MethodGet, Path: "/projects/:id/repository/tags"},
	}

	report := differences(committed, now)

	want := strings.Join([]string{
		"",
		"  now issued and not in the committed inventory (5):",
		"    internal/tools/issues GET /projects/:id/issues ?per_page,state",
		"    internal/tools/issues POST /projects/:id/issues {description,title}",
		"    internal/tools/epics POST /api/graphql query group $fullPath,iid",
		"    internal/tools/branches GET /projects/:id/repository/branches",
		"    internal/tools/commits POST /projects/:id/repository/commits {actions} {{actions[][action],actions[][file_path]}}",
		"  in the committed inventory and no longer issued (2):",
		"    internal/tools/milestones GET /projects/:id/repository/branches",
		"    internal/tools/issues PUT /projects/:id/issues/:issue_id ?confidential {assignee_ids}",
	}, "\n")
	if report != want {
		t.Errorf("report =\n%s\nwant\n%s", report, want)
	}
}

// TestDifferences_ManyOrUnreadable_StaysReadable verifies the edges of the
// report: a change too large to print is capped rather than dumped into a CI
// log, a change of exactly the cap is listed whole with no remainder line, and
// a committed file that is not this format leaves the failure to stand on its
// own. The listed rows are counted, since a report that printed all of them and
// still said how many it had left out would read as capped and not be.
func TestDifferences_ManyOrUnreadable_StaysReadable(t *testing.T) {
	many := make([]row, 0, maxReportedDifferences+3)
	for i := range cap(many) {
		many = append(many, row{Package: "internal/tools/issues", Kind: "rest", Method: http.MethodGet, Path: "/projects/:id/thing" + string(rune('a'+i))})
	}
	listed := func(report string) int {
		return strings.Count(report, "\n    internal/tools/issues GET ")
	}

	t.Run("a change larger than the cap", func(t *testing.T) {
		report := differences(render(nil), many)
		if got := listed(report); got != maxReportedDifferences {
			t.Errorf("listed %d rows, want the cap of %d: %q", got, maxReportedDifferences, report)
		}
		if !strings.HasSuffix(report, "\n    and 3 more") {
			t.Errorf("report = %q, want it to end by counting the 3 it left out", report)
		}
	})
	t.Run("a change of exactly the cap", func(t *testing.T) {
		report := differences(render(nil), many[:maxReportedDifferences])
		if got := listed(report); got != maxReportedDifferences {
			t.Errorf("listed %d rows, want all %d: %q", got, maxReportedDifferences, report)
		}
		if strings.Contains(report, "\n    and ") {
			t.Errorf("report = %q, want no remainder line when nothing was left out", report)
		}
	})
	t.Run("a committed file in another format", func(t *testing.T) {
		if report := differences([]byte("not json at all"), many); report != "" {
			t.Errorf("report = %q, want nothing", report)
		}
	})
}

// TestRender_Inventory_IsIndentedJSONEndingInANewline verifies the artifact is
// shaped like every other text file here, since a diff is the whole point of
// committing it.
func TestRender_Inventory_IsIndentedJSONEndingInANewline(t *testing.T) {
	content := render([]row{{Package: "internal/tools/issues", Kind: "rest", Method: "GET", Path: "/projects/:id/issues"}})

	if !strings.HasSuffix(string(content), "\n") {
		t.Error("the rendered inventory does not end in a newline")
	}
	var decoded requestinventory.Inventory
	if err := json.Unmarshal(content, &decoded); err != nil {
		t.Fatalf("Unmarshal error = %v", err)
	}
	if decoded.Note == "" {
		t.Error("the rendered inventory carries no note saying where it comes from")
	}
	if len(decoded.Requests) != 1 || decoded.Requests[0].Path != "/projects/:id/issues" {
		t.Errorf("requests = %+v, want the one row it was given", decoded.Requests)
	}
}
