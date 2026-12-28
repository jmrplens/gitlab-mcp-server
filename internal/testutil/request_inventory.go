// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// InventoryDirEnv names the directory every request a test issues through
// [NewTestClient] is recorded into. Recording is off unless it is set, so an
// ordinary `go test` run pays nothing for it.
//
// The path must be absolute. A test binary runs with its own package
// directory as the working directory, so a relative path would scatter one
// shard per package under 178 different directories and the merge would find
// none of them. A relative value is refused rather than resolved, because
// resolving it would produce exactly that scattering silently.
//
// It carries the project's prefix but is not one of the settings
// internal/config resolves: it configures the test harness, cmd/server never
// reads it, and there is no legacy spelling of it to warn anybody about. That
// is the same standing the developer-only MODELEVAL_* variables have.
const InventoryDirEnv = "GITLAB_MCP_TEST_INVENTORY_DIR"

const (
	// kindREST and kindGraphQL are the two shapes of request this server
	// makes, and they are recorded differently: a REST call is a method, a
	// path and query keys, a GraphQL call is one path and a document.
	kindREST    = "rest"
	kindGraphQL = "graphql"

	// modulePath is this module, trimmed off a recorded package so a row says
	// internal/tools/issues rather than repeating the module in every line.
	modulePath = "github.com/jmrplens/gitlab-mcp-server/v3"

	// testPackageSuffix is what the compiler appends to the import path of an
	// external test package. The requests a `package issues_test` file issues
	// belong to the issues package as plainly as the ones its internal tests
	// issue.
	testPackageSuffix = "_test"

	// unknownPackage is recorded when the walk runs out of frames without
	// leaving this package or reaching the harness, which a stack deeper than
	// maxStackDepth could do. It is written down rather than guessed at.
	unknownPackage = "unknown"

	// maxStackDepth bounds the walk. Four frames separate a test from
	// [NewTestClient] today and the margin is for a test helper or two in
	// between, not for an arbitrarily deep stack.
	maxStackDepth = 32

	// shardPattern names a shard. One process writes one shard, so package
	// binaries running in parallel never write to the same file and no
	// cross-process locking is needed.
	shardPattern = "requests-*.jsonl"

	// jsonContentType is what an answer of the mocks declares, and a request
	// whose body carries field names worth recording. In a request it is
	// matched as a substring of a lowercased header, since client-go sends
	// "application/json" and a charset parameter is allowed after it.
	jsonContentType = "application/json"

	// multipartFormType is what an upload declares, matched as the prefix of
	// a lowercased header, which a boundary parameter follows.
	multipartFormType = "multipart/form-data"

	// shardDirPerm is the mode the shard directory is created with. It holds
	// nothing secret, but nothing needs to read it either except the merge
	// that runs as the same user.
	shardDirPerm = 0o750
)

// maxRecordedFormBytes is the most of a multipart body the recorder reads to
// name its fields. A test's upload is a few kilobytes, so the bound is about
// a test that streams a large file through the mock, whose bytes this would
// otherwise hold. It is a variable so a test can put a form either side of it.
var maxRecordedFormBytes = 8 << 20

// requestRecord is one request a test issued, as one line of the shard file.
//
// The field names are the contract between the recorder and
// cmd/gen_request_inventory, which declares the same shape to read these lines
// back. It is not shared as a Go type on purpose: this package embeds the
// pinned GraphQL schema and net/http/httptest, and a command that imported it
// would carry both into a binary that has no use for either.
type requestRecord struct {
	Package string `json:"package"`
	Test    string `json:"test"`
	Kind    string `json:"kind"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	// Query holds the parameter names of a REST call, sorted and deduplicated.
	// The values are left out because a value is a fixture and a name is part
	// of the request we make.
	Query []string `json:"query,omitempty"`
	// Body holds the top-level field names of a JSON request body, or the
	// part names of a multipart form, on the same terms. Without it a
	// mutating row carries a method and a path and nothing else, which is
	// most of what this server sends and the half where a wrong field name
	// lives.
	Body []string `json:"body,omitempty"`
	// Members holds the names nested under a JSON body's top-level fields,
	// spelled the way GitLab's params spell them in a form: `report_data[name]`
	// for a key of an object, `actions[][type]` for a key of the objects a list
	// holds. Body records only the top level, and a route that declares the
	// members of a list or a hash (a policy's actions, a pack's expiry) is
	// otherwise told only that the container was sent, never which of its
	// members were.
	Members []string `json:"members,omitempty"`
	// Operation and Variables describe a GraphQL call the way Path and Query
	// describe a REST one. See [graphQLShape].
	Operation string   `json:"operation,omitempty"`
	Variables []string `json:"variables,omitempty"`
	// Identifiers counts, per placeholder of Path, how many distinct raw
	// values this row has been seen with so far. It is the one thing the
	// templating discards that a reader of the inventory needs: a row says
	// which endpoint was reached and never with how many identifiers, and a
	// handler that hard-codes one looks exactly like a handler that reads the
	// caller's when every fixture uses the same value.
	//
	// It is a running count rather than a total, because the recorder has no
	// shutdown hook to write a total from. A line is written whenever the
	// count rises, so the shard carries 1, then 2, then 3, and the merge takes
	// the highest. The values themselves are never written: a value is a
	// fixture and a count is a property of the suite's reach.
	Identifiers map[string]int `json:"identifiers,omitempty"`
}

// requestOrigin is the attribution the transport can honestly make: the Go
// package that built the client, and the test that built it.
//
// It is not the action, and the reason is where the recording sits rather than
// any law about what can be known. Nothing on the wire names an action, and at
// the point a request is observed nothing on the stack does either, because
// the httptest server answers on its own goroutine while the test goroutine
// that called the handler is blocked somewhere this code cannot see. A
// RoundTripper on the client would see it: an outgoing request is dispatched
// on the caller's own goroutine, so the action handler's frame is still there.
// That seam is not taken here because the frame names a Go function and the
// gate asks about a catalog action, and the two are not the same thing: the
// catalog's route is a closure over the handler (toolutil.RouteAction), so
// turning a frame into an action ID means recording the handler's function
// identity on the spec, in production code, for a test artifact. The honest
// coarse attribution was worth more than a mapping that is a guess, since the
// whole point of this dimension is to be believed when it says an action's
// request was never seen.
//
// What that misses is worth stating plainly. A package owning thirty actions
// produces one bucket of rows, so the inventory answers "the issues package
// issues these requests" and not "issue.list issues this one". A test name is
// a strong hint at the action and no more, which is why it is recorded as
// provenance and never parsed into one: an attribution that is a guess would
// be worse than the honest coarse one, since the whole point of this dimension
// is to be believed when it says an action's request was never seen.
type requestOrigin struct {
	pkg  string
	test string
}

// requestReporter is the part of [testing.TB] the recorder uses. It is an
// interface so the reporting paths are reachable from a test with a recorder
// standing in, rather than only by failing the test that exercises them.
type requestReporter interface {
	Errorf(format string, args ...any)
}

// recorders holds one recorder per directory, so the thousands of clients a
// suite builds share one shard file and one seen set. Keying on the directory
// rather than caching the first lookup keeps [testing.T.Setenv] meaningful in
// this package's own tests.
var (
	recordersMu sync.Mutex
	recorders   = map[string]*recorder{}
)

// recorder writes one shard of the request inventory.
type recorder struct {
	dir string

	mu   sync.Mutex
	file *os.File
	// seen holds the lines already written, so a path exercised by two
	// hundred assertions costs two hundred map lookups and one write.
	seen map[string]bool
	// identifiers holds, per row and per placeholder, the distinct raw values
	// that position has been seen with, which is what
	// [requestRecord.Identifiers] counts. It is the one thing the recorder
	// remembers beyond the lines it has written, and it is bounded by how many
	// identifiers the fixtures use rather than by how many requests they make.
	identifiers map[identifierKey]map[string]bool
	// stopped is set once something has gone wrong and been reported, so a
	// broken directory produces one failure and not one per request.
	stopped bool
}

// identifierKey names one placeholder of one row: the row the merge will fold
// a record into, and the position inside its path.
//
// The row is spelled without the test, because the merge folds tests together
// and the question is what the package reached the endpoint with. Two tests of
// one package that use different projects are two distinct values of one row,
// which is exactly the evidence this exists to collect.
type identifierKey struct {
	row         string
	placeholder string
}

// inventoryRecorder returns the recorder for the configured directory, or nil
// when recording is off.
func inventoryRecorder() *recorder {
	dir := strings.TrimSpace(os.Getenv(InventoryDirEnv))
	if dir == "" {
		return nil
	}
	recordersMu.Lock()
	defer recordersMu.Unlock()
	if existing, ok := recorders[dir]; ok {
		return existing
	}
	created := &recorder{dir: dir, seen: map[string]bool{}}
	recorders[dir] = created
	return created
}

// releaseRecorders closes every open shard and forgets it, so a later run
// against the same directory opens a new one.
//
// Nothing in a real run needs this: one shard belongs to one test process, and
// the operating system flushes and closes it at exit. Windows needs it in a
// test. A directory holding an open file cannot be removed there, so a test
// recording into t.TempDir() fails in cleanup with "the process cannot access
// the file because it is being used by another process", after every one of its
// own assertions has passed.
func releaseRecorders() {
	recordersMu.Lock()
	defer recordersMu.Unlock()
	for dir, rec := range recorders {
		rec.release()
		delete(recorders, dir)
	}
}

// release closes this recorder's shard. A recorder that never opened one, or
// that already stopped, has nothing to close.
func (rec *recorder) release() {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.file == nil {
		return
	}
	_ = rec.file.Close()
	rec.file = nil
}

// recordingHandler wraps next so every request reaching the mock is recorded,
// and returns next unchanged when recording is off.
//
// The origin is resolved here rather than per request because this runs on the
// test's own goroutine, inside [NewTestClient], which is the last moment the
// calling package is on the stack.
func recordingHandler(tb testing.TB, next http.Handler) http.Handler {
	tb.Helper()
	rec := inventoryRecorder()
	if rec == nil {
		return next
	}
	origin := requestOrigin{pkg: callerPackage(), test: tb.Name()}
	if origin.pkg == recorderPackage {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.observe(tb, origin, r)
		next.ServeHTTP(w, r)
	})
}

// recorderPackage is this package, and a client built here records nothing:
// the inventory answers what this server sends GitLab, and a fixture this
// harness sends itself to exercise its own mock is not that. It is a variable
// so this package's own end-to-end test can point it elsewhere and still drive
// the wiring, which is the one thing a test in here cannot check any other
// way.
var recorderPackage = shortPackage(packageOf(selfFunctionName()))

// selfFunctionName names this very function, which is how the package is read
// off the runtime rather than written down twice.
//
// A stack that yields no frame needs no branch of its own: the walk then names
// the empty package, which no recorded origin can equal, so the exemption
// simply never fires.
func selfFunctionName() string {
	counters := make([]uintptr, 1)
	depth := runtime.Callers(1, counters)
	frame, _ := runtime.CallersFrames(counters[:depth]).Next()
	return frame.Function
}

// observe records one request. It runs on the httptest server's goroutine, so
// it reports with Errorf and never aborts
// (.github/instructions/test-goroutines.instructions.md).
func (rec *recorder) observe(reporter requestReporter, origin requestOrigin, r *http.Request) {
	record, identifiers, ok := describeRequest(origin, r)
	if !ok {
		return
	}
	record.Identifiers = rec.countIdentifiers(record, identifiers)
	// A struct of strings, string slices and a string-keyed map always
	// marshals, so there is no error here to report and no branch worth
	// carrying for one.
	line, _ := json.Marshal(record) //nolint:errchkjson // see above
	rec.writeLine(reporter, string(line))
}

// countIdentifiers folds one request's raw identifier values into what its row
// has already been seen with, and reports the distinct count per placeholder.
//
// It takes the lock itself rather than sharing [recorder.writeLine]'s, and the
// gap between the two is harmless because a count only ever rises: two
// goroutines that compute 2 and 3 and then write in the other order still leave
// the shard carrying 3, and the merge takes the highest of a row's lines.
func (rec *recorder) countIdentifiers(record requestRecord, values map[string][]string) map[string]int {
	if len(values) == 0 {
		return nil
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.identifiers == nil {
		rec.identifiers = map[identifierKey]map[string]bool{}
	}
	row := strings.Join([]string{record.Package, record.Kind, record.Method, record.Path, record.Operation}, " ")
	counts := make(map[string]int, len(values))
	for placeholder, seen := range values {
		key := identifierKey{row: row, placeholder: placeholder}
		distinct := rec.identifiers[key]
		if distinct == nil {
			distinct = map[string]bool{}
			rec.identifiers[key] = distinct
		}
		for _, value := range seen {
			distinct[value] = true
		}
		counts[placeholder] = len(distinct)
	}
	return counts
}

// describeRequest turns one request into the row it belongs in and the raw
// values its path carried, reporting false for a request that has no shape
// worth recording.
func describeRequest(origin requestOrigin, r *http.Request) (requestRecord, map[string][]string, bool) {
	path, identifiers := templatePath(r.URL.EscapedPath())
	record := requestRecord{
		Package: origin.pkg,
		Test:    origin.test,
		Kind:    kindREST,
		Method:  r.Method,
		Path:    path,
	}

	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, graphQLPath) {
		record.Query = queryKeys(r)
		record.Body, record.Members = bodyKeys(r)
		return record, identifiers, true
	}

	document, ok := recordedGraphQLDocument(r)
	if !ok {
		return requestRecord{}, nil, false
	}
	shape, ok := summarizeGraphQL(document)
	if !ok {
		return requestRecord{}, nil, false
	}
	record.Kind = kindGraphQL
	record.Operation = shape.Operation
	record.Variables = shape.Variables
	return record, identifiers, true
}

// queryKeys lists the query parameter names of a request, sorted and
// deduplicated.
func queryKeys(r *http.Request) []string {
	values := r.URL.Query()
	if len(values) == 0 {
		return nil
	}
	return slices.Sorted(maps.Keys(values))
}

// bodyKeys lists the field names of a request body, sorted, and puts the body
// back for the mock to read: the top-level keys of a JSON object, or the names
// of a multipart form's parts, and beside them the names a JSON body nests
// under its top-level keys (see [jsonBodyKeys]). Any other body records no
// names.
func bodyKeys(r *http.Request) (fields, members []string) {
	if r.Body == nil {
		return nil, nil
	}
	contentType := r.Header.Get("Content-Type")
	if strings.HasPrefix(strings.ToLower(contentType), multipartFormType) {
		return formFieldNames(r, contentType), nil
	}
	if !strings.Contains(strings.ToLower(contentType), jsonContentType) {
		return nil, nil
	}
	return jsonBodyKeys(r)
}

// jsonBodyKeys lists the top-level field names of a JSON request body, and
// apart from them every name nested under one, each spelled as its path of
// keys in brackets with `[]` for a list it crosses ([nestedNames]).
//
// It reports no names rather than a failure for a body that is not a JSON
// object: an array or a bare value carries no field names to record, and a
// body this cannot parse is the mock's business rather than the inventory's.
func jsonBodyKeys(r *http.Request) (fields, members []string) {
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return nil, nil
	}
	// An empty object needs no case of its own: slices.Sorted of no keys is
	// nil, the same answer a body that is not an object gets.
	var object map[string]any
	if json.Unmarshal(body, &object) != nil {
		return nil, nil
	}
	nested := map[string]struct{}{}
	for name, value := range object {
		nestedNames(name, value, nested)
	}
	if len(nested) > 0 {
		members = slices.Sorted(maps.Keys(nested))
	}
	return slices.Sorted(maps.Keys(object)), members
}

// nestedNames adds to names every key value holds below prefix: a key of an
// object as prefix[key], and the keys of the elements of a list as
// prefix[][key], the spelling Rails gives a form's nested params. A scalar,
// and a list of scalars, add nothing, since prefix itself is already named
// by whoever called this.
func nestedNames(prefix string, value any, names map[string]struct{}) {
	switch node := value.(type) {
	case map[string]any:
		for key, member := range node {
			name := prefix + "[" + key + "]"
			names[name] = struct{}{}
			nestedNames(name, member, names)
		}
	case []any:
		for _, element := range node {
			nestedNames(prefix+"[]", element, names)
		}
	}
}

// formFieldNames lists the names of a multipart form's parts, the file's
// among them, each once however many values it carries.
//
// client-go's UploadRequest writes the file first and every option after it
// as a field, so the names are what an upload sent, the way a JSON body's
// keys are. The form is read only up to [maxRecordedFormBytes]: a larger one
// records no names, since the fields come after the file, and the bytes read
// are put back in front of the rest unread, so a test streaming a large file
// through the mock does not hold it in memory here. A body that fails to read
// records nothing, and a form that stops part way records the parts before
// the break, both being the mock's business rather than the inventory's.
func formFieldNames(r *http.Request, contentType string) []string {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || params["boundary"] == "" {
		return nil
	}
	head, err := io.ReadAll(io.LimitReader(r.Body, int64(maxRecordedFormBytes)+1))
	r.Body = restoredBody{Reader: io.MultiReader(bytes.NewReader(head), r.Body), Closer: r.Body}
	if err != nil || len(head) > maxRecordedFormBytes {
		return nil
	}
	names := map[string]bool{}
	parts := multipart.NewReader(bytes.NewReader(head), params["boundary"])
	for part, partErr := parts.NextPart(); partErr == nil; part, partErr = parts.NextPart() {
		names[part.FormName()] = true
	}
	return slices.Sorted(maps.Keys(names))
}

// restoredBody is a request body put back after a read: what was read in
// front of what was not, closed through the body it came from.
type restoredBody struct {
	io.Reader
	io.Closer
}

// recordedGraphQLDocument reads the document out of a request body and puts the
// body back for the mock to read. It shares [graphQLDocument] with the schema
// gate, so a request one of them judges is a request the other records: an
// upload arrives as a multipart form, and reading only the JSON envelope left
// every mutation carrying a file out of the inventory.
//
// It reports false for a body it cannot read or that carries no document, and
// neither is reported as a failure here: the schema gate one hop away already
// reports an unreadable body, and reporting it twice would name the same defect
// twice.
func recordedGraphQLDocument(r *http.Request) (string, bool) {
	body, err := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return "", false
	}
	request, ok := graphQLDocument(r.Header.Get("Content-Type"), body)
	if !ok {
		return "", false
	}
	return request.Query, true
}

// writeLine appends one line to the shard, skipping a line already written.
func (rec *recorder) writeLine(reporter requestReporter, line string) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.stopped || rec.seen[line] {
		return
	}
	if rec.file == nil {
		if !filepath.IsAbs(rec.dir) {
			rec.stopf(reporter, "%s must be an absolute path, got %q: a test binary runs in its own package directory, so a relative one writes a shard nothing will find", InventoryDirEnv, rec.dir)
			return
		}
		file, err := createShard(rec.dir)
		if err != nil {
			rec.stopf(reporter, "could not open a request inventory shard in %s: %v", rec.dir, err)
			return
		}
		rec.file = file
	}
	// The write is deliberately unbuffered, and that is what makes the shard
	// safe to never close: the recorder is process-global with no shutdown
	// hook to hang a Close on, so a buffer would lose whatever its tail held
	// when the test binary exits. One write syscall per new line is cheap
	// because a line is written once however many times its request is made.
	if _, err := rec.file.WriteString(line + "\n"); err != nil {
		rec.stopf(reporter, "could not write a request inventory shard: %v", err)
		return
	}
	rec.seen[line] = true
}

// stopf reports one failure and silences the recorder for the rest of the run.
// The caller holds rec.mu.
func (rec *recorder) stopf(reporter requestReporter, format string, args ...any) {
	rec.stopped = true
	reporter.Errorf(format, args...)
}

// createShard opens this process's shard file. It is a variable so the
// failure branch is reachable from a test: the suite runs as root often
// enough that a directory made read-only is not read-only.
var createShard = func(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, shardDirPerm); err != nil {
		return nil, err
	}
	return os.CreateTemp(dir, shardPattern)
}

// callerPackage names the package that called into this one, repository
// relative.
//
// Reading the package off the runtime rather than off a file path keeps it
// correct whether or not the build trimmed paths, and reading it here rather
// than at the request keeps it correct at all: a request is observed on the
// httptest server's goroutine, whose stack knows nothing about the test that
// caused it.
func callerPackage() string {
	counters := make([]uintptr, maxStackDepth)
	depth := runtime.Callers(1, counters)
	frames := runtime.CallersFrames(counters[:depth])
	return packageOutside(func() (string, bool) {
		frame, more := frames.Next()
		return frame.Function, more
	})
}

// packageOutside walks function names outward from this package's own frame
// and names the package that called in.
//
// The walk takes its own package from the first frame rather than writing it
// down, so moving this file needs no edit here. Reaching the test harness
// without having left this package means this package called itself, which is
// what its own tests do, and the answer is this package. Ifs rather than a
// tagless switch, so the mutation tool, which cannot see a case expression,
// measures each condition.
func packageOutside(next func() (string, bool)) string {
	self := ""
	for {
		function, more := next()
		pkg := packageOf(function)
		if self == "" {
			self = pkg
		} else if pkg != "" {
			if stackBoundaries[pkg] {
				return shortPackage(self)
			}
			if pkg != self {
				return shortPackage(pkg)
			}
		}
		if !more {
			return unknownPackage
		}
	}
}

// stackBoundaries are the packages that end the walk because no caller of
// [NewTestClient] can be one of them: testing runs the test and runtime
// finishes the goroutine.
var stackBoundaries = map[string]bool{"testing": true, "runtime": true}

// packageOf splits a runtime function name into the package that declares it.
// A function name is <import path>.<function>, and the import path is the only
// part that may contain a slash, so the first dot after the last slash is the
// separator.
func packageOf(function string) string {
	slash := strings.LastIndex(function, "/")
	dot := strings.Index(function[slash+1:], ".")
	if dot == -1 {
		return ""
	}
	return function[:slash+1+dot]
}

// shortPackage renders an import path the way a row prints it: repository
// relative, with an external test package folded into the package it tests.
func shortPackage(path string) string {
	return strings.TrimSuffix(strings.TrimPrefix(path, modulePath+"/"), testPackageSuffix)
}
