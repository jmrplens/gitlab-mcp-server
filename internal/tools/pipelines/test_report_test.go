// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// suiteErrorText is the reason GitLab gives for a JUnit report it could not
// parse, as TestSuiteEntity documents it.
const suiteErrorText = "JUnit XML parsing failed: 1:1: FATAL: Document is empty"

// recordedTestReport is a test report as the route presents it with
// details: a suite with an errored, a failed, a passed and a skipped case in
// GitLab's order, the skipped one carrying the parsed <skipped message=".."/>
// element as an object, and a suite whose JUnit file did not parse.
const recordedTestReport = `{
	"total_time":1.5,"total_count":4,"success_count":1,"failed_count":1,"skipped_count":1,"error_count":1,
	"test_suites":[
		{"name":"rspec","total_time":1.5,"total_count":4,"success_count":1,"failed_count":1,"skipped_count":1,"error_count":1,
		 "suite_error":null,
		 "test_cases":[
			{"status":"error","name":"raises","classname":"spec.Errors","file":"./spec/errors_spec.rb","execution_time":0.5,
			 "system_output":"RuntimeError: boom\n\nSystem Out:\n\nstarting","stack_trace":null,"recent_failures":null},
			{"status":"failed","name":"compares","classname":"spec.Compare","file":"./spec/compare_spec.rb","execution_time":0.4,
			 "system_output":"expected 1, got 2","stack_trace":null,"recent_failures":{"count":3,"base_branch":"main"},
			 "attachment_url":"https://gitlab.example.com/g/p/-/jobs/7/artifacts/file/shot.png"},
			{"status":"success","name":"passes","classname":"spec.Pass","file":null,"execution_time":0.1,
			 "system_output":null,"stack_trace":null,"recent_failures":null},
			{"status":"skipped","name":"waits","classname":"spec.Skip","file":null,"execution_time":0,
			 "system_output":{"message":"pending"},"stack_trace":null,"recent_failures":null}
		 ]},
		{"name":"broken","total_time":0,"total_count":0,"success_count":0,"failed_count":0,"skipped_count":0,"error_count":0,
		 "suite_error":"` + suiteErrorText + `","test_cases":[]}
	]
}`

// recordedTestReportSummary is the summary of the same pipeline: total as the
// object GitLab sends, and each suite with its build IDs and suite_error.
const recordedTestReportSummary = `{
	"total":{"time":1.5,"count":4,"success":1,"failed":1,"skipped":1,"error":1,"suite_error":"` + suiteErrorText + `"},
	"test_suites":[
		{"name":"rspec","total_time":1.5,"total_count":4,"success_count":1,"failed_count":1,"skipped_count":1,"error_count":1,
		 "build_ids":[7],"suite_error":null},
		{"name":"broken","total_time":0,"total_count":0,"success_count":0,"failed_count":0,"skipped_count":0,"error_count":0,
		 "build_ids":[8],"suite_error":"` + suiteErrorText + `"}
	]
}`

// respondOn answers body to a GET of path and refuses anything else.
func respondOn(t *testing.T, path, body string) http.HandlerFunc {
	t.Helper()
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == path {
			testutil.RespondJSON(w, http.StatusOK, body)
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}
}

// asJSONObject marshals v and decodes it back as a generic object, so a test
// reads the keys the output publishes rather than the Go fields behind them.
func asJSONObject(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var obj map[string]any
	if err = json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	return obj
}

// TestGetTestReport_PublishedKeys_CarryTestCasesAndSuiteError reads the
// published JSON of a recorded report: each suite carries test_cases and
// suite_error under GitLab's names, the cases in GitLab's order, the skipped
// case's system_output the object GitLab parsed, and the suite whose JUnit
// file did not parse its reason and no case.
func TestGetTestReport_PublishedKeys_CarryTestCasesAndSuiteError(t *testing.T) {
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", recordedTestReport))

	out, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() error = %v", err)
	}
	suites, _ := asJSONObject(t, out)["test_suites"].([]any)
	if len(suites) != 2 {
		t.Fatalf("test_suites = %v, want two suites", suites)
	}
	first, _ := suites[0].(map[string]any)
	cases, ok := first["test_cases"].([]any)
	if !ok || len(cases) != 4 {
		t.Fatalf("test_suites[0].test_cases = %#v, want the four cases GitLab sent", first["test_cases"])
	}
	if v, present := first["suite_error"]; !present || v != nil {
		t.Errorf("test_suites[0].suite_error = %#v (present %v), want null", v, present)
	}
	var statuses []string
	for _, c := range cases {
		row, _ := c.(map[string]any)
		status, _ := row["status"].(string)
		statuses = append(statuses, status)
	}
	if got, want := statuses, []string{"error", "failed", "success", "skipped"}; !slices.Equal(got, want) {
		t.Errorf("case statuses = %v, want GitLab's order %v", got, want)
	}
	skipped, _ := cases[3].(map[string]any)
	if obj, isObject := skipped["system_output"].(map[string]any); !isObject || obj["message"] != "pending" {
		t.Errorf("skipped system_output = %#v, want the object {message: pending}", skipped["system_output"])
	}
	broken, _ := suites[1].(map[string]any)
	if broken["suite_error"] != suiteErrorText {
		t.Errorf("test_suites[1].suite_error = %#v, want %q", broken["suite_error"], suiteErrorText)
	}
	if brokenCases, isList := broken["test_cases"].([]any); !isList || len(brokenCases) != 0 {
		t.Errorf("test_suites[1].test_cases = %#v, want an empty list", broken["test_cases"])
	}
}

// TestGetTestReportSummary_PublishedKeys_CarryTotalAsGitLabSendsIt reads the
// published JSON of a recorded summary: total is the object GitLab sends,
// suite_error included, and each suite carries its suite_error.
func TestGetTestReportSummary_PublishedKeys_CarryTotalAsGitLabSendsIt(t *testing.T) {
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report_summary", recordedTestReportSummary))

	out, err := GetTestReportSummary(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReportSummary() error = %v", err)
	}
	obj := asJSONObject(t, out)
	total, ok := obj["total"].(map[string]any)
	if !ok {
		t.Fatalf("total = %#v, want the object GitLab sends", obj["total"])
	}
	wantTotal := map[string]any{
		"time": 1.5, "count": 4.0, "success": 1.0, "failed": 1.0, "skipped": 1.0, "error": 1.0, "suite_error": suiteErrorText,
	}
	if !reflect.DeepEqual(total, wantTotal) {
		t.Errorf("total = %#v, want %#v", total, wantTotal)
	}
	flattened := []string{"total_time", "total_count", "success_count", "failed_count", "skipped_count", "error_count"}
	if leftover := slices.DeleteFunc(slices.Clone(flattened), func(key string) bool { _, present := obj[key]; return !present }); len(leftover) > 0 {
		t.Errorf("the summary still publishes the flattened keys %v", leftover)
	}
	suites, _ := obj["test_suites"].([]any)
	if len(suites) != 2 {
		t.Fatalf("test_suites = %v, want two suites", suites)
	}
	first, _ := suites[0].(map[string]any)
	if v, present := first["suite_error"]; !present || v != nil {
		t.Errorf("test_suites[0].suite_error = %#v (present %v), want null", v, present)
	}
	second, _ := suites[1].(map[string]any)
	if second["suite_error"] != suiteErrorText {
		t.Errorf("test_suites[1].suite_error = %#v, want %q", second["suite_error"], suiteErrorText)
	}
}

// TestGetTestReport_RecordedReport_ConvertsEveryKey holds the whole
// conversion of the recorded report: the totals, each suite's counts and
// suite_error, and every key of every case, a stack trace GitLab sent as
// null published as null and a recent failure as the object it is.
func TestGetTestReport_RecordedReport_ConvertsEveryKey(t *testing.T) {
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", recordedTestReport))

	got, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() error = %v", err)
	}
	want := TestReportOutput{
		TotalTime: 1.5, TotalCount: 4, SuccessCount: 1, FailedCount: 1, SkippedCount: 1, ErrorCount: 1,
		TestSuites: []TestSuiteOutput{
			{
				Name: "rspec", TotalTime: 1.5, TotalCount: 4, SuccessCount: 1, FailedCount: 1, SkippedCount: 1, ErrorCount: 1,
				TestCases: []TestCaseOutput{
					{
						Status: "error", Name: "raises", Classname: "spec.Errors", File: "./spec/errors_spec.rb", ExecutionTime: 0.5,
						SystemOutput: "RuntimeError: boom\n\nSystem Out:\n\nstarting",
					},
					{
						Status: "failed", Name: "compares", Classname: "spec.Compare", File: "./spec/compare_spec.rb", ExecutionTime: 0.4,
						SystemOutput:   "expected 1, got 2",
						RecentFailures: &RecentFailuresOutput{Count: 3, BaseBranch: "main"},
						AttachmentURL:  "https://gitlab.example.com/g/p/-/jobs/7/artifacts/file/shot.png",
					},
					{Status: "success", Name: "passes", Classname: "spec.Pass", ExecutionTime: 0.1},
					{Status: "skipped", Name: "waits", Classname: "spec.Skip", SystemOutput: map[string]any{"message": "pending"}},
				},
			},
			{Name: "broken", SuiteError: new(suiteErrorText), TestCases: []TestCaseOutput{}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetTestReport()\n got %#v\nwant %#v", got, want)
	}
}

// TestGetTestReportSummary_RecordedSummary_ConvertsEveryKey holds the whole
// conversion of the recorded summary.
func TestGetTestReportSummary_RecordedSummary_ConvertsEveryKey(t *testing.T) {
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report_summary", recordedTestReportSummary))

	got, err := GetTestReportSummary(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReportSummary() error = %v", err)
	}
	want := TestReportSummaryOutput{
		Total: TestReportTotalOutput{Time: 1.5, Count: 4, Success: 1, Failed: 1, Skipped: 1, Error: 1, SuiteError: new(suiteErrorText)},
		TestSuites: []TestSuiteSummaryOutput{
			{Name: "rspec", TotalTime: 1.5, TotalCount: 4, SuccessCount: 1, FailedCount: 1, SkippedCount: 1, ErrorCount: 1, BuildIDs: []int64{7}},
			{Name: "broken", BuildIDs: []int64{8}, SuiteError: new(suiteErrorText)},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetTestReportSummary()\n got %#v\nwant %#v", got, want)
	}
}

// TestGetTestReport_SuiteErrorNotAString_IsAnError proves the capture's decode
// is checked: client-go does not model suite_error and decodes the body
// whatever it holds, so a suite_error that is not a string reaches only the
// capture, which refuses it rather than publishing a suite with no error.
func TestGetTestReport_SuiteErrorNotAString_IsAnError(t *testing.T) {
	body := `{"test_suites":[{"name":"rspec","suite_error":5,"test_cases":[]}]}`
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", body))

	_, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err == nil || !strings.Contains(err.Error(), "pipelineGetTestReport") {
		t.Fatalf("GetTestReport() error = %v, want one naming pipelineGetTestReport", err)
	}
}

// TestGetTestReport_NullEntries_AreSkipped proves a suite or a case GitLab
// sent as null publishes as an empty suite and no case, rather than
// dereferencing what client-go decoded as a nil pointer.
func TestGetTestReport_NullEntries_AreSkipped(t *testing.T) {
	body := `{"test_suites":[null,{"name":"rspec","test_cases":[null,{"status":"success","name":"passes"}]}]}`
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", body))

	got, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() error = %v", err)
	}
	if len(got.TestSuites) != 2 || got.TestSuites[0].Name != "" || len(got.TestSuites[0].TestCases) != 0 {
		t.Fatalf("suites = %#v, want an empty first suite", got.TestSuites)
	}
	if cases := got.TestSuites[1].TestCases; len(cases) != 1 || cases[0].Name != "passes" {
		t.Errorf("second suite's cases = %#v, want the one case that is not null", cases)
	}
}

// TestGetTestReport_SuiteOverTheCap_KeepsItsHeadAndCountsTheRest drives the
// per-suite bound through the handler, at the bound and one case over it.
func TestGetTestReport_SuiteOverTheCap_KeepsItsHeadAndCountsTheRest(t *testing.T) {
	tests := []struct {
		name        string
		cases       int
		wantKept    int
		wantOmitted int
	}{
		{"at the cap", maxSuiteTestCases, maxSuiteTestCases, 0},
		{"one over the cap", maxSuiteTestCases + 1, maxSuiteTestCases, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := testReportBody(t, [][]string{repeatStatus("success", tt.cases)})
			client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", body))

			got, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
			if err != nil {
				t.Fatalf("GetTestReport() error = %v", err)
			}
			suite := got.TestSuites[0]
			if len(suite.TestCases) != tt.wantKept || suite.TestCasesOmitted != tt.wantOmitted {
				t.Errorf("kept %d and omitted %d, want %d and %d", len(suite.TestCases), suite.TestCasesOmitted, tt.wantKept, tt.wantOmitted)
			}
		})
	}
}

// TestGetTestReport_SeveralSuites_SliceEachByTheReportBudget drives the
// report's budget through the handler: each suite publishes the prefix the
// budget leaves it and counts the rest as omitted, so a later suite's
// failures are published before an earlier suite's passing cases and the
// budget, not the per-suite bound alone, decides what the last suite keeps.
func TestGetTestReport_SeveralSuites_SliceEachByTheReportBudget(t *testing.T) {
	failing := func(n int) []string { return repeatStatus(testCaseStatusFailed, n) }
	passing := func(n int) []string { return repeatStatus("success", n) }
	tests := []struct {
		name        string
		suites      [][]string
		wantKept    []int
		wantOmitted []int
	}{
		{
			"a later suite's failures before an earlier suite's passes",
			[][]string{passing(100), passing(100), failing(80)},
			[]int{100, 70, 80},
			[]int{0, 30, 0},
		},
		{
			"the last suite cut at the report's budget",
			[][]string{passing(100), passing(100), passing(100)},
			[]int{100, 100, 50},
			[]int{0, 0, 50},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", testReportBody(t, tt.suites)))

			got, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
			if err != nil {
				t.Fatalf("GetTestReport() error = %v", err)
			}
			if len(got.TestSuites) != len(tt.suites) {
				t.Fatalf("published %d suites, want %d", len(got.TestSuites), len(tt.suites))
			}
			kept := make([]int, len(got.TestSuites))
			omitted := make([]int, len(got.TestSuites))
			for i, s := range got.TestSuites {
				kept[i], omitted[i] = len(s.TestCases), s.TestCasesOmitted
			}
			if !slices.Equal(kept, tt.wantKept) || !slices.Equal(omitted, tt.wantOmitted) {
				t.Errorf("kept %v and omitted %v, want %v and %v", kept, omitted, tt.wantKept, tt.wantOmitted)
			}
		})
	}
}

// TestKeptTestCases_ReportBudget_GoesToFailuresFirst holds the share of the
// report's budget: each suite keeps a prefix, at most the suite's bound, and
// a later suite's failures are kept before an earlier suite's passing cases.
func TestKeptTestCases_ReportBudget_GoesToFailuresFirst(t *testing.T) {
	failing := func(n int) []string { return repeatStatus(testCaseStatusFailed, n) }
	passing := func(n int) []string { return repeatStatus("success", n) }
	tests := []struct {
		name   string
		suites [][]string
		want   []int
	}{
		{"under every bound", [][]string{passing(3), append(failing(2), passing(1)...)}, []int{3, 3}},
		{"exactly the report's budget", [][]string{passing(100), passing(100), passing(50)}, []int{100, 100, 50}},
		{"one over the report's budget", [][]string{passing(100), passing(100), passing(51)}, []int{100, 100, 50}},
		{
			"a later suite's failures before an earlier suite's passes",
			[][]string{passing(100), passing(100), failing(80)},
			[]int{100, 70, 80},
		},
		{
			"errored and failed cases count as failing, a skipped one ends the prefix",
			[][]string{passing(100), passing(100), slices.Concat(repeatStatus(testCaseStatusError, 40), failing(40), repeatStatus("skipped", 20))},
			[]int{100, 70, 80},
		},
		{"a suite over its own bound", [][]string{failing(150)}, []int{100}},
		{"failures alone over the report's budget", [][]string{failing(100), failing(100), failing(100)}, []int{100, 100, 50}},
		{
			"a passing case gets nothing once failures used the budget",
			[][]string{failing(100), failing(100), append(failing(60), passing(10)...)},
			[]int{100, 100, 50},
		},
		{"no suites", nil, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			suites := make([][]*gl.PipelineTestCases, 0, len(tt.suites))
			for _, statuses := range tt.suites {
				var cases []*gl.PipelineTestCases
				for _, status := range statuses {
					cases = append(cases, &gl.PipelineTestCases{Status: status})
				}
				suites = append(suites, cases)
			}
			if got := keptTestCases(suites); !slices.Equal(got, tt.want) {
				t.Errorf("keptTestCases() = %v, want %v", got, tt.want)
			}
		})
	}
	t.Run("a suite with no cases", func(t *testing.T) {
		if got := keptTestCases([][]*gl.PipelineTestCases{nil, {{Status: "success"}}}); !slices.Equal(got, []int{0, 1}) {
			t.Errorf("keptTestCases() = %v, want [0 1]", got)
		}
	})
}

// TestGetTestReport_NullCasesAmongFailures_TakeNoSlotAndAreNotOmitted drives
// a report whose cases hold null entries before and among the failures,
// through the handler: a null neither ends the failing prefix, so the later
// suite's failures are kept before the earlier suites' passing cases, nor
// takes a slot of the report's budget, nor counts in test_cases_omitted,
// which counts only cases GitLab sent that test_cases leaves out.
func TestGetTestReport_NullCasesAmongFailures_TakeNoSlotAndAreNotOmitted(t *testing.T) {
	caseJSON := func(status string, n int) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = fmt.Sprintf(`{"status":%q,"name":"c%d"}`, status, i)
		}
		return strings.Join(parts, ",")
	}
	nulls := func(n int) string { return strings.TrimSuffix(strings.Repeat("null,", n), ",") }
	body := `{"test_suites":[` +
		`{"name":"a","test_cases":[` + caseJSON("success", 100) + `]},` +
		`{"name":"b","test_cases":[` + caseJSON("success", 100) + `]},` +
		`{"name":"c","test_cases":[` + nulls(5) + `,` + caseJSON(testCaseStatusFailed, 30) + `,` + nulls(5) + `,` + caseJSON(testCaseStatusFailed, 50) + `]}` +
		`]}`
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", body))

	got, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() error = %v", err)
	}
	// The 80 failures of c take their share first, a keeps its 100, and b
	// gets the 70 the budget of 250 has left: had a null ended c's failing
	// prefix, c would have kept 50 entries, nulls among them, and omitted 40.
	want := []struct{ kept, omitted int }{{100, 0}, {70, 30}, {80, 0}}
	for i, w := range want {
		suite := got.TestSuites[i]
		t.Run(suite.Name, func(t *testing.T) {
			if len(suite.TestCases) != w.kept || suite.TestCasesOmitted != w.omitted {
				t.Errorf("keeps %d cases and omits %d, want %d and %d", len(suite.TestCases), suite.TestCasesOmitted, w.kept, w.omitted)
			}
		})
	}
}

// TestBoundedSuiteFields_Bounds_CutTheNameAndTheSuiteError holds a suite's
// name to [maxTestCaseFieldBytes] and its suite_error to
// [maxSuiteErrorBytes], each flagged when cut and kept whole at its bound, in
// the report and in the summary, whose total's suite_error is bounded too.
func TestBoundedSuiteFields_Bounds_CutTheNameAndTheSuiteError(t *testing.T) {
	long := func(n int) *string { s := strings.Repeat("x", n); return &s }
	tests := []struct {
		name      string
		suiteName string
		err       *string
		wantName  int
		wantErr   int
		truncated bool
	}{
		{name: "both within their bounds", suiteName: strings.Repeat("n", maxTestCaseFieldBytes), err: long(maxSuiteErrorBytes), wantName: maxTestCaseFieldBytes, wantErr: maxSuiteErrorBytes},
		{name: "a name over its bound", suiteName: strings.Repeat("n", maxTestCaseFieldBytes+1), wantName: maxTestCaseFieldBytes, wantErr: -1, truncated: true},
		{name: "a suite_error over its bound", suiteName: "rspec", err: long(maxSuiteErrorBytes + 1), wantName: 5, wantErr: maxSuiteErrorBytes, truncated: true},
		{name: "no suite_error", suiteName: "rspec", wantName: 5, wantErr: -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, suiteErr, truncated := boundedSuiteFields(tt.suiteName, tt.err)
			gotErr := -1
			if suiteErr != nil {
				gotErr = len(*suiteErr)
			}
			if len(name) != tt.wantName || gotErr != tt.wantErr || truncated != tt.truncated {
				t.Errorf("boundedSuiteFields() = name of %d bytes, suite_error of %d, truncated %v; want %d, %d, %v",
					len(name), gotErr, truncated, tt.wantName, tt.wantErr, tt.truncated)
			}
		})
	}

	longError := strings.Repeat("e", maxSuiteErrorBytes+10)
	longName := strings.Repeat("n", maxTestCaseFieldBytes+10)
	t.Run("through the report", func(t *testing.T) {
		body := fmt.Sprintf(`{"test_suites":[{"name":%q,"suite_error":%q,"test_cases":[]}]}`, longName, longError)
		client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", body))
		got, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
		if err != nil {
			t.Fatalf("GetTestReport() error = %v", err)
		}
		suite := got.TestSuites[0]
		if len(suite.Name) != maxTestCaseFieldBytes || suite.SuiteError == nil || len(*suite.SuiteError) != maxSuiteErrorBytes || !suite.FieldsTruncated {
			t.Errorf("suite = name of %d bytes, suite_error %v, fields_truncated %v; want both cut and flagged", len(suite.Name), suite.SuiteError != nil, suite.FieldsTruncated)
		}
	})
	t.Run("through the summary", func(t *testing.T) {
		body := fmt.Sprintf(`{"total":{"suite_error":%q},"test_suites":[{"name":%q,"suite_error":%q}]}`, longError, longName, longError)
		client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report_summary", body))
		got, err := GetTestReportSummary(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
		if err != nil {
			t.Fatalf("GetTestReportSummary() error = %v", err)
		}
		suite := got.TestSuites[0]
		if len(suite.Name) != maxTestCaseFieldBytes || suite.SuiteError == nil || len(*suite.SuiteError) != maxSuiteErrorBytes || !suite.FieldsTruncated {
			t.Errorf("summary suite = name of %d bytes, fields_truncated %v; want both cut and flagged", len(suite.Name), suite.FieldsTruncated)
		}
		if got.Total.SuiteError == nil || len(*got.Total.SuiteError) != maxSuiteErrorBytes || !got.Total.SuiteErrorTruncated {
			t.Errorf("summary total suite_error not cut and flagged: truncated %v", got.Total.SuiteErrorTruncated)
		}
	})
}

// TestBoundedSystemOutput_Bound_KeepsTheHeadOnARune holds the per-case
// output bound at its edge, for text and for an object GitLab parsed.
func TestBoundedSystemOutput_Bound_KeepsTheHeadOnARune(t *testing.T) {
	atCap := strings.Repeat("a", maxTestCaseOutputBytes)
	// A two-byte rune straddling the bound: the head stops before it.
	straddling := strings.Repeat("a", maxTestCaseOutputBytes-1) + "é"
	bigObject := map[string]any{"message": strings.Repeat("m", maxTestCaseOutputBytes)}
	tests := []struct {
		name          string
		in            any
		want          any
		wantTruncated bool
	}{
		{"null", nil, nil, false},
		{"text at the bound", atCap, atCap, false},
		{"text one byte over", atCap + "b", atCap, true},
		{"a rune across the bound", straddling, strings.Repeat("a", maxTestCaseOutputBytes-1), true},
		{"a small object", map[string]any{"message": "pending"}, map[string]any{"message": "pending"}, false},
		{"an object over the bound", bigObject, textHead(jsonText(bigObject), maxTestCaseOutputBytes), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, truncated := boundedSystemOutput(tt.in)
			if !reflect.DeepEqual(got, tt.want) || truncated != tt.wantTruncated {
				t.Errorf("boundedSystemOutput() = (%.40q…, %v), want (%.40q…, %v)", got, truncated, tt.want, tt.wantTruncated)
			}
		})
	}
}

// TestTextHead_BoundInsideARune_StopsBeforeIt holds where a head ends when
// its bound falls inside a rune, and that text whose every byte up to the
// bound continues a rune, which no valid text is, has an empty head.
func TestTextHead_BoundInsideARune_StopsBeforeIt(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		limit int
		want  string
	}{
		{"the rune begins at the bound", "abé", 2, "ab"},
		{"the bound is inside the second rune", "é€", 4, "é"},
		{"the bound is inside the first rune", "€", 2, ""},
		{"no byte begins a rune", "\x80\x80\x80", 2, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := textHead(tt.in, tt.limit); got != tt.want {
				t.Errorf("textHead(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
			}
		})
	}
}

// TestJSONText_Unmarshalable_FallsBackToItsPrintedForm covers the one value
// json.Marshal refuses, which no decoded body can hold.
func TestJSONText_Unmarshalable_FallsBackToItsPrintedForm(t *testing.T) {
	ch := make(chan int)
	if got := jsonText(ch); got != fmt.Sprint(ch) {
		t.Errorf("jsonText(chan) = %q, want its printed form", got)
	}
}

// TestTestCaseOutputs_StackTrace_PublishesWhatGitLabSent proves a stack trace
// is published when a parser sets one, which none does today.
func TestTestCaseOutputs_StackTrace_PublishesWhatGitLabSent(t *testing.T) {
	got := testCaseOutputs([]*gl.PipelineTestCases{{Status: testCaseStatusFailed, StackTrace: "at spec.rb:3"}})
	if len(got) != 1 || got[0].StackTrace == nil || *got[0].StackTrace != "at spec.rb:3" {
		t.Errorf("testCaseOutputs() = %#v, want the stack trace", got)
	}
}

// TestTestCaseOutputs_CopiedFields_AreCutToTheirHead holds the strings a case
// copies from the uploaded JUnit file, which GitLab does not cut: a name,
// classname or file over [maxTestCaseFieldBytes] keeps its head on a whole
// rune, a stack trace over [maxTestCaseOutputBytes] keeps its head, an
// attachment_url over the field bound is left out, and fields_truncated says
// so; a field at its bound is published whole and sets nothing.
func TestTestCaseOutputs_CopiedFields_AreCutToTheirHead(t *testing.T) {
	atBound := strings.Repeat("n", maxTestCaseFieldBytes)
	straddling := strings.Repeat("n", maxTestCaseFieldBytes-1) + "é"
	overBound := strings.Repeat("n", 4<<20)
	traceAtBound := strings.Repeat("s", maxTestCaseOutputBytes)
	url := "https://gitlab.example.com/a/b/-/jobs/1/artifacts/file/" + atBound
	tests := []struct {
		name          string
		in            gl.PipelineTestCases
		want          TestCaseOutput
		wantTruncated bool
	}{
		{
			"every field at its bound",
			gl.PipelineTestCases{Name: atBound, Classname: atBound, File: atBound, AttachmentURL: atBound, StackTrace: traceAtBound},
			TestCaseOutput{Name: atBound, Classname: atBound, File: atBound, AttachmentURL: atBound, StackTrace: new(traceAtBound)},
			false,
		},
		{"a name of megabytes", gl.PipelineTestCases{Name: overBound}, TestCaseOutput{Name: atBound}, true},
		{"a name with a rune across the bound", gl.PipelineTestCases{Name: straddling}, TestCaseOutput{Name: atBound[:maxTestCaseFieldBytes-1]}, true},
		{"a classname over the bound", gl.PipelineTestCases{Classname: overBound}, TestCaseOutput{Classname: atBound}, true},
		{"a file over the bound", gl.PipelineTestCases{File: overBound}, TestCaseOutput{File: atBound}, true},
		{"an attachment_url over the bound", gl.PipelineTestCases{AttachmentURL: url}, TestCaseOutput{}, true},
		{
			"a stack trace over its bound",
			gl.PipelineTestCases{StackTrace: traceAtBound + "s"},
			TestCaseOutput{StackTrace: new(traceAtBound)},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := tt.in
			got := testCaseOutputs([]*gl.PipelineTestCases{&in})
			if len(got) != 1 {
				t.Fatalf("testCaseOutputs() published %d cases, want 1", len(got))
			}
			c := got[0]
			if c.Name != tt.want.Name || c.Classname != tt.want.Classname || c.File != tt.want.File || c.AttachmentURL != tt.want.AttachmentURL {
				t.Errorf("fields are %d, %d, %d and %d bytes (name, classname, file, attachment_url), want %d, %d, %d and %d",
					len(c.Name), len(c.Classname), len(c.File), len(c.AttachmentURL),
					len(tt.want.Name), len(tt.want.Classname), len(tt.want.File), len(tt.want.AttachmentURL))
			}
			if (c.StackTrace == nil) != (tt.want.StackTrace == nil) || (c.StackTrace != nil && *c.StackTrace != *tt.want.StackTrace) {
				t.Errorf("stack_trace is not the head of what GitLab sent")
			}
			if c.FieldsTruncated != tt.wantTruncated {
				t.Errorf("fields_truncated = %v, want %v", c.FieldsTruncated, tt.wantTruncated)
			}
		})
	}
}

// TestFormatTestReportMarkdown_OversizedName_IsCutInTheTableAndHeading reads
// a report whose failing case has a name of megabytes: the structured case
// and the Markdown's table row and fence heading each carry the name's head
// and nothing past it, so the text stays within the field bound.
func TestFormatTestReportMarkdown_OversizedName_IsCutInTheTableAndHeading(t *testing.T) {
	body := `{"test_suites":[{"name":"unit","failed_count":1,"total_count":1,"test_cases":[{"status":"failed","name":"` +
		strings.Repeat("n", 4<<20) + `","system_output":"boom"}]}]}`
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", body))
	out, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() error = %v", err)
	}
	if c := out.TestSuites[0].TestCases[0]; len(c.Name) != maxTestCaseFieldBytes || !c.FieldsTruncated {
		t.Errorf("published name is %d bytes with fields_truncated %v, want %d and true", len(c.Name), c.FieldsTruncated, maxTestCaseFieldBytes)
	}
	md := FormatTestReportMarkdown(out)
	head := strings.Repeat("n", maxTestCaseFieldBytes)
	if got := strings.Count(md, head); got != 2 {
		t.Errorf("the name's head appears %d times in the Markdown, want 2 (table row and heading)", got)
	}
	if strings.Contains(md, head+"n") {
		t.Error("the Markdown carries the name past its head")
	}
}

// TestSuiteErrorAt_PastTheCapture_IsNil covers a suite the capture did not
// read, which the same bytes cannot produce.
func TestSuiteErrorAt_PastTheCapture_IsNil(t *testing.T) {
	if got := (capturedTestReport{}).suiteErrorAt(0); got != nil {
		t.Errorf("suiteErrorAt(0) = %v, want nil", got)
	}
}

// TestTestReport_Requests_CarryTheHandlersContext proves both reads send
// their request with the caller's context.
func TestTestReport_Requests_CarryTheHandlersContext(t *testing.T) {
	tests := []struct {
		name string
		call func(context.Context, *gitlabclient.Client) error
	}{
		{"report", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetTestReport(ctx, c, GetInput{ProjectID: "42", PipelineID: 10})
			return err
		}},
		{"summary", func(ctx context.Context, c *gitlabclient.Client) error {
			_, err := GetTestReportSummary(ctx, c, GetInput{ProjectID: "42", PipelineID: 10})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, client := testutil.CancelOnArrival(t, func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, http.StatusOK, `{}`)
			})
			if err := tt.call(ctx, client); !errors.Is(err, context.Canceled) {
				t.Errorf("error = %v after the context was cancelled mid-flight, want context.Canceled", err)
			}
		})
	}
}

// TestTestReport_Usage_StatesTheBounds holds the served Usage to the bounds
// the handler applies, since it states them as numbers.
func TestTestReport_Usage_StatesTheBounds(t *testing.T) {
	specs := ActionSpecs(testutil.NewTestClient(t, http.NotFoundHandler()))
	i := slices.IndexFunc(specs, func(spec toolutil.ActionSpec) bool { return spec.Name == "test_report" })
	if i < 0 {
		t.Fatal("no test_report spec")
	}
	want := fmt.Sprintf("at most %d per suite and %d per report", maxSuiteTestCases, maxReportTestCases)
	if !strings.Contains(specs[i].Usage, want) {
		t.Errorf("pipeline.test_report Usage = %q, want it to state %q", specs[i].Usage, want)
	}
}

// testReportBody is a report body of one suite per entry, each holding a case
// of each status named, in order.
func testReportBody(t *testing.T, suites [][]string) string {
	t.Helper()
	type tc struct {
		Status string `json:"status"`
		Name   string `json:"name"`
	}
	type suite struct {
		Name      string `json:"name"`
		TestCases []tc   `json:"test_cases"`
	}
	body := struct {
		TestSuites []suite `json:"test_suites"`
	}{}
	for i, statuses := range suites {
		s := suite{Name: fmt.Sprintf("suite-%d", i), TestCases: []tc{}}
		for j, status := range statuses {
			s.TestCases = append(s.TestCases, tc{Status: status, Name: fmt.Sprintf("case-%d", j)})
		}
		body.TestSuites = append(body.TestSuites, s)
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return string(raw)
}

// repeatStatus is n copies of status.
func repeatStatus(status string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = status
	}
	return out
}

// TestFormatTestReportMarkdown_RecordedReport_ListsTheFailingCases renders the
// recorded report: the suite GitLab could not parse reads as not parsed with
// its reason beside it rather than as zero tests, and the errored and failed
// cases are listed with their output fenced, the passed and skipped ones
// left to the structured test_cases.
func TestFormatTestReportMarkdown_RecordedReport_ListsTheFailingCases(t *testing.T) {
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report", recordedTestReport))
	out, err := GetTestReport(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReport() error = %v", err)
	}
	want := "## Pipeline Test Report\n\n" +
		"- **Total**: 4\n- **Time**: 1.50s\n- **Passed**: 1\n- **Failed**: 1\n- **Skipped**: 1\n- **Errors**: 1\n" +
		"\n### Test Suites\n\n" +
		"| Suite | Total | Passed | Failed | Skipped | Errors | Time |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| rspec | 4 | 1 | 1 | 1 | 1 | 1.50s |\n" +
		"| broken | not parsed |  |  |  |  |  |\n" +
		"\n### Suite Errors\n\n" +
		"| Suite | Error |\n| --- | --- |\n" +
		"| broken | " + suiteErrorText + " |\n" +
		"\n### Failing Test Cases\n\n" +
		"| Suite | Status | Name | Classname | File | Time |\n" +
		"| --- | --- | --- | --- | --- | --- |\n" +
		"| rspec | error | raises | spec.Errors | ./spec/errors_spec.rb | 0.50s |\n" +
		"| rspec | failed | compares | spec.Compare | ./spec/compare_spec.rb | 0.40s |\n" +
		"\n### rspec › raises\n\n```text\nRuntimeError: boom\n\nSystem Out:\n\nstarting\n```\n" +
		"\n### rspec › compares\n\n```text\nexpected 1, got 2\n```\n" +
		reportHints
	if got := FormatTestReportMarkdown(out); got != want {
		t.Errorf("FormatTestReportMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatTestReportSummaryMarkdown_RecordedSummary_ShowsTheSuiteErrors
// renders the recorded summary: total's suite_error as a row, and the suite
// GitLab could not parse as not parsed with its reason.
func TestFormatTestReportSummaryMarkdown_RecordedSummary_ShowsTheSuiteErrors(t *testing.T) {
	client := testutil.NewTestClient(t, respondOn(t, pathPipeline10+"/test_report_summary", recordedTestReportSummary))
	out, err := GetTestReportSummary(context.Background(), client, GetInput{ProjectID: "42", PipelineID: 10})
	if err != nil {
		t.Fatalf("GetTestReportSummary() error = %v", err)
	}
	want := "## Pipeline Test Report Summary\n\n" +
		"- **Total**: 4\n- **Time**: 1.50s\n- **Passed**: 1\n- **Failed**: 1\n- **Skipped**: 1\n- **Errors**: 1\n" +
		"- **Suite error**: " + suiteErrorText + "\n" +
		"\n### Test Suites\n\n" +
		"| Suite | Total | Passed | Failed | Skipped | Errors | Time |\n" +
		"| --- | --- | --- | --- | --- | --- | --- |\n" +
		"| rspec | 4 | 1 | 1 | 1 | 1 | 1.50s |\n" +
		"| broken | not parsed |  |  |  |  |  |\n" +
		"\n### Suite Errors\n\n" +
		"| Suite | Error |\n| --- | --- |\n" +
		"| broken | " + suiteErrorText + " |\n" +
		summaryHints
	if got := FormatTestReportSummaryMarkdown(out); got != want {
		t.Errorf("FormatTestReportSummaryMarkdown()\n got %q\nwant %q", got, want)
	}
}

// TestFormatTestReportMarkdown_FailureOutput_IsFencedAndEscaped holds the
// escaping of what the test run wrote: an output holding a fence of its own
// is wrapped in a longer one, so it cannot close the block and turn the rest
// into Markdown, and a name with a pipe stays one table cell.
func TestFormatTestReportMarkdown_FailureOutput_IsFencedAndEscaped(t *testing.T) {
	out := TestReportOutput{FailedCount: 1, TestSuites: []TestSuiteOutput{{
		Name: "unit", FailedCount: 1,
		TestCases: []TestCaseOutput{{Status: testCaseStatusFailed, Name: "a | b", Classname: "c", SystemOutput: "before\n```\n## injected\n```\nafter"}},
	}}}
	got := FormatTestReportMarkdown(out)
	if want := "| unit | failed | a &#124; b | c | - | 0.00s |\n"; !strings.Contains(got, want) {
		t.Errorf("FormatTestReportMarkdown() = %q, want the row %q", got, want)
	}
	if want := "\n````text\nbefore\n```\n## injected\n```\nafter\n````\n"; !strings.Contains(got, want) {
		t.Errorf("FormatTestReportMarkdown() = %q, want the output in the longer fence %q", got, want)
	}
}

// TestFormatTestReportMarkdown_Bounds_SayWhatTheyLeaveOut holds each Markdown
// bound at its edge and the note it writes when it bites.
func TestFormatTestReportMarkdown_Bounds_SayWhatTheyLeaveOut(t *testing.T) {
	failingSuite := func(n int, output string) TestSuiteOutput {
		s := TestSuiteOutput{Name: "unit", FailedCount: int64(n)}
		for i := range n {
			s.TestCases = append(s.TestCases, TestCaseOutput{Status: testCaseStatusFailed, Name: fmt.Sprintf("case-%d", i), SystemOutput: output})
		}
		return s
	}
	listNote := func(shown, of int) string {
		return fmt.Sprintf("%d of the report's %d failed or errored cases are listed.", shown, of)
	}
	cutNote := "Each output above is at most its first 2 KiB"
	tests := []struct {
		name    string
		suite   TestSuiteOutput
		want    []string
		notWant []string
	}{
		{"failing cases at the bound", failingSuite(maxMarkdownFailingCases, "x"), []string{"### unit › case-49"}, []string{"cases are listed", cutNote}},
		{
			"one failing case over the bound", failingSuite(maxMarkdownFailingCases+1, "x"),
			[]string{"### unit › case-49", listNote(maxMarkdownFailingCases, maxMarkdownFailingCases+1)},
			[]string{"case-50"},
		},
		{"output at the bound", failingSuite(1, strings.Repeat("o", maxMarkdownCaseOutputBytes)), nil, []string{cutNote}},
		{"output one byte over", failingSuite(1, strings.Repeat("o", maxMarkdownCaseOutputBytes+1)), []string{cutNote}, nil},
		{
			"output one byte over before a short one",
			TestSuiteOutput{Name: "unit", FailedCount: 2, TestCases: []TestCaseOutput{
				{Status: testCaseStatusFailed, Name: "long", SystemOutput: strings.Repeat("o", maxMarkdownCaseOutputBytes+1)},
				{Status: testCaseStatusFailed, Name: "short", SystemOutput: "x"},
			}},
			[]string{"### unit › short", cutNote},
			nil,
		},
		{
			"output cut by the structured bound",
			TestSuiteOutput{Name: "unit", FailedCount: 1, TestCases: []TestCaseOutput{{Status: testCaseStatusFailed, Name: "n", SystemOutput: "short", SystemOutputTruncated: true}}},
			[]string{cutNote},
			nil,
		},
		{
			"a null output writes no fence",
			TestSuiteOutput{Name: "unit", FailedCount: 1, TestCases: []TestCaseOutput{{Status: testCaseStatusFailed, Name: "n"}}},
			[]string{"| unit | failed | n |"},
			[]string{"### unit › n"},
		},
		{
			"an object output is shown as JSON",
			TestSuiteOutput{Name: "unit", ErrorCount: 1, TestCases: []TestCaseOutput{{Status: testCaseStatusError, Name: "n", SystemOutput: map[string]any{"message": "m"}}}},
			[]string{"```text\n{\"message\":\"m\"}\n```"},
			nil,
		},
		{
			"cases test_cases left out",
			TestSuiteOutput{Name: "unit", TestCasesOmitted: 7},
			[]string{"test_cases leaves out 7 cases GitLab sent", fmt.Sprintf("at most %d cases per suite and %d per report", maxSuiteTestCases, maxReportTestCases)},
			nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatTestReportMarkdown(TestReportOutput{TestSuites: []TestSuiteOutput{tt.suite}})
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("Markdown does not contain %q:\n%s", want, got)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(got, notWant) {
					t.Errorf("Markdown contains %q:\n%s", notWant, got)
				}
			}
		})
	}
}
