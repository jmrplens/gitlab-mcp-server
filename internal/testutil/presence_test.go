// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"maps"
	"strings"
	"testing"
)

// TestAssertPresence_SendsTheBaseWithEachCase holds the runner to calling the
// handler once per case with the shared parameters and the case's own, and to
// leaving the shared ones as they were for the next case.
func TestAssertPresence_SendsTheBaseWithEachCase(t *testing.T) {
	base := map[string]any{"project_id": "42"}
	var sent []map[string]any
	AssertPresence(t, base, []PresenceCase{
		{Name: "a value", Params: map[string]any{"level": "40"}, Want: map[string]string{"project_id": "42", "level": "40"}},
		{Name: "left out", Want: map[string]string{"project_id": "42", "level": ""}},
	}, func(_ *testing.T, params map[string]any) Carried {
		sent = append(sent, params)
		return func(name string) (string, bool) {
			value, ok := params[name].(string)
			return value, ok
		}
	})
	if len(sent) != 2 || len(sent[0]) != 2 || len(sent[1]) != 1 {
		t.Errorf("the handler was called with %v, want the base with the level and then the base alone", sent)
	}
	if !maps.Equal(base, map[string]any{"project_id": "42"}) {
		t.Errorf("the base became %v, want it unchanged", base)
	}
}

// TestReportPresence_ReportsEachWayARequestMissesTheCase holds the assertion
// to a parameter that was dropped, one that was invented and one sent with
// another value, and to silence when the request is the one the case wants.
func TestReportPresence_ReportsEachWayARequestMissesTheCase(t *testing.T) {
	tests := []struct {
		name    string
		request map[string]string
		want    string
		report  string
	}{
		{name: "the zero reached GitLab", request: map[string]string{"level": "0"}, want: "0"},
		{name: "the zero was dropped", want: "0", report: `level = "" (sent false), want "0" (sent true)`},
		{name: "left out stays out"},
		{name: "left out was sent", request: map[string]string{"level": "0"}, report: `level = "0" (sent true), want "" (sent false)`},
		{name: "another value", request: map[string]string{"level": "0"}, want: "40", report: `level = "0" (sent true), want "40" (sent true)`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reporter := &recordingReporter{}
			reportPresence(reporter, PresenceCase{Want: map[string]string{"level": tt.want}}, func(name string) (string, bool) {
				value, ok := tt.request[name]
				return value, ok
			})
			if tt.report == "" && len(reporter.messages) != 0 {
				t.Errorf("reportPresence reported %q, want silence", reporter.messages)
			}
			if tt.report != "" && (len(reporter.messages) != 1 || !strings.Contains(reporter.joined(), tt.report)) {
				t.Errorf("reportPresence reported %q, want one report containing %q", reporter.messages, tt.report)
			}
		})
	}
}
