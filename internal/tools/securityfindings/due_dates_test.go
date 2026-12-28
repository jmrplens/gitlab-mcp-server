// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// due_dates_test.go covers setting and removing due dates: that a removal is
// sent only when asked for, that a list GitLab would read otherwise is refused
// whole, and that an answer in part is carried rather than reported as done.
package securityfindings

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

const otherUUID = "550e8400-e29b-41d4-a716-446655440002"

// TestSetDueDates_SetAndRemove_SendsEachAsGiven verifies the whole exchange:
// a date goes as written, a removal as null, and what GitLab did not change
// comes back beside the counts.
func TestSetDueDates_SetAndRemove_SendsEachAsGiven(t *testing.T) {
	var sent sentGraphQL
	date := "2027-01-31"
	out, err := SetDueDates(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
		`{"data":{"bulkSetVulnerabilityFindingsDueDates":{"assigned":1,"removed":0,"skipped":2,"errors":[{"findingUuid":"`+otherUUID+`","code":"not_found","message":"Finding not found."}]}}`+besideAnswer+`}`,
	)), SetDueDatesInput{ProjectPath: testProjectPath, Updates: []DueDateUpdate{
		{FindingUUID: testUUID, DueDate: &date},
		{FindingUUID: otherUUID, ClearDueDate: true},
	}})
	if err != nil {
		t.Fatalf("SetDueDates() error = %v", err)
	}
	wantVars := map[string]any{"projectPath": testProjectPath, "updates": []any{
		map[string]any{"findingUuid": testUUID, "dueDate": "2027-01-31"},
		map[string]any{"findingUuid": otherUUID, "dueDate": nil},
	}}
	if got := sent.one(t).Variables; !reflect.DeepEqual(got, wantVars) {
		t.Errorf("variables = %v, want %v", got, wantVars)
	}
	want := SetDueDatesOutput{
		Assigned: 1, Removed: 0, Skipped: 2,
		Errors:  []DueDateError{{FindingUUID: otherUUID, Code: "not_found", Message: "Finding not found."}},
		partial: "security_finding_remediation_schedule GraphQL errors: boom",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("SetDueDates() = %+v, want %+v", out, want)
	}
}

// TestSetDueDates_OneCountMissing_IsNotReadAsZero verifies that an answer
// without one of the three counts is no answer, whichever it is.
func TestSetDueDates_OneCountMissing_IsNotReadAsZero(t *testing.T) {
	for _, payload := range []string{
		`{"assigned":null,"removed":0,"skipped":0,"errors":[]}`,
		`{"assigned":1,"removed":null,"skipped":0,"errors":[]}`,
		`{"assigned":1,"removed":0,"skipped":null,"errors":[]}`,
	} {
		t.Run(payload, func(t *testing.T) {
			var sent sentGraphQL
			_, err := SetDueDates(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
				`{"data":{"bulkSetVulnerabilityFindingsDueDates":`+payload+`}}`,
			)), SetDueDatesInput{ProjectPath: testProjectPath, Updates: []DueDateUpdate{{FindingUUID: testUUID, ClearDueDate: true}}})
			if err == nil || !strings.Contains(err.Error(), "without the counts") {
				t.Errorf("error = %v, want one that says the counts are missing", err)
			}
		})
	}
}

// manyUpdates names n findings, each once.
func manyUpdates(n int) []DueDateUpdate {
	updates := make([]DueDateUpdate, n)
	for i := range updates {
		updates[i] = DueDateUpdate{FindingUUID: fmt.Sprintf("550e8400-e29b-41d4-a716-%012x", i), ClearDueDate: true}
	}
	return updates
}

// TestSetDueDates_TheLongestList_IsSent verifies that the limit itself is
// accepted.
func TestSetDueDates_TheLongestList_IsSent(t *testing.T) {
	var sent sentGraphQL
	out, err := SetDueDates(t.Context(), testutil.NewTestClient(t, sent.answering(t, http.StatusOK,
		`{"data":{"bulkSetVulnerabilityFindingsDueDates":{"assigned":0,"removed":1000,"skipped":0,"errors":[]}}}`,
	)), SetDueDatesInput{ProjectPath: testProjectPath, Updates: manyUpdates(1000)})
	if err != nil || out.Removed != 1000 || out.Errors != nil {
		t.Fatalf("SetDueDates() = %+v, %v, want 1000 removed", out, err)
	}
	if got, _ := sent.one(t).Variables["updates"].([]any); len(got) != 1000 {
		t.Errorf("%d updates were sent, want 1000", len(got))
	}
}

// TestSetDueDates_WhatGitLabWouldReadOtherwise_IsRefusedWhole verifies that
// nothing is sent when one of the updates is not what its caller can have
// meant, and that the error says which.
func TestSetDueDates_WhatGitLabWouldReadOtherwise_IsRefusedWhole(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("a request was sent")
	}))
	date, empty, impossible, timestamp := "2027-01-31", "", "2027-02-30", "2027-01-31T00:00:00Z"
	good := DueDateUpdate{FindingUUID: testUUID, DueDate: &date}
	for _, tc := range []struct {
		name    string
		project string
		updates []DueDateUpdate
		want    string
	}{
		{"no project", "", []DueDateUpdate{good}, "project_path is required"},
		{"no findings", testProjectPath, nil, "updates takes between 1 and 1000 findings, and got 0"},
		{"too many", testProjectPath, manyUpdates(1001), "updates takes between 1 and 1000 findings, and got 1001"},
		{"no uuid", testProjectPath, []DueDateUpdate{good, {DueDate: &date}}, `updates[1]: finding_uuid "" is not a UUID`},
		{"upper case", testProjectPath, []DueDateUpdate{{FindingUUID: strings.ToUpper(testUUID), DueDate: &date}}, "updates[0]: finding_uuid"},
		{"no dashes", testProjectPath, []DueDateUpdate{{FindingUUID: strings.ReplaceAll(testUUID, "-", ""), DueDate: &date}}, "updates[0]: finding_uuid"},
		{"neither", testProjectPath, []DueDateUpdate{{FindingUUID: testUUID}}, "names neither due_date nor clear_due_date"},
		{"both", testProjectPath, []DueDateUpdate{{FindingUUID: testUUID, DueDate: &date, ClearDueDate: true}}, "names both due_date and clear_due_date"},
		{"an empty date", testProjectPath, []DueDateUpdate{{FindingUUID: testUUID, DueDate: &empty}}, `due_date "" is not a date as YYYY-MM-DD; clear_due_date: true removes one`},
		{"a day that is not", testProjectPath, []DueDateUpdate{{FindingUUID: testUUID, DueDate: &impossible}}, `due_date "2027-02-30" is not a date`},
		{"a time", testProjectPath, []DueDateUpdate{{FindingUUID: testUUID, DueDate: &timestamp}}, `is not a date`},
		{"twice", testProjectPath, []DueDateUpdate{good, {FindingUUID: otherUUID, DueDate: &date}, {FindingUUID: testUUID, ClearDueDate: true}}, "updates[2]: finding " + testUUID + " is named by updates[0] already"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := SetDueDates(t.Context(), client, SetDueDatesInput{ProjectPath: tc.project, Updates: tc.updates})
			if err == nil || !strings.HasPrefix(err.Error(), "security_finding_remediation_schedule: ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want one naming %q", err, tc.want)
			}
		})
	}
}
