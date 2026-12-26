// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package testutil

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// TestReleaseCases_EachAnswer_IsReadAsTheCaseSays holds every case of the
// table to what the client itself makes of the answer, so a test driven by the
// table cannot expect of a handler what RunsRelease does not decide, and holds
// the stand-in to counting the version apart from every other request. The
// first release of a major is a case of its own, since the release before it
// belongs to another major.
func TestReleaseCases_EachAnswer_IsReadAsTheCaseSays(t *testing.T) {
	for _, minor := range []int{10, 0} {
		t.Run(fmt.Sprintf("19.%d", minor), func(t *testing.T) { assertCasesRead(t, 19, minor) })
	}
}

// assertCasesRead holds every case of release major.minor to what the client
// makes of its answer.
func assertCasesRead(t *testing.T, major, minor int) {
	t.Helper()
	for _, tt := range ReleaseCases(major, minor) {
		t.Run(tt.Name, func(t *testing.T) {
			gitlab := &VersionedGitLab{
				VersionStatus: tt.Status, VersionBody: tt.Body,
				Next: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { RespondJSON(w, http.StatusOK, `{"id":1}`) }),
			}
			client := NewTestClient(t, gitlab)
			reads, reports := client.RunsRelease(t.Context(), major, minor)
			if reads != tt.Reads || !tt.Reads && reports != tt.Reports {
				t.Errorf("RunsRelease(%d, %d) = %v, %q, want %v, %q", major, minor, reads, reports, tt.Reads, tt.Reports)
			}
			if tt.Name == "the release before" && tt.Reports == fmt.Sprintf("this instance reports %d.-1.4-ee", major) {
				t.Errorf("the release before %d.%d is no version: %q", major, minor, tt.Reports)
			}
			if gitlab.Asked() != 1 || gitlab.Sent() != 0 {
				t.Errorf("counted %d version read(s) and %d other request(s), want one and none", gitlab.Asked(), gitlab.Sent())
			}
			if _, _, err := client.GL().Users.CurrentUser(gl.WithContext(t.Context())); err != nil {
				t.Fatalf("CurrentUser() error = %v, want the next handler's answer", err)
			}
			if gitlab.Asked() != 1 || gitlab.Sent() != 1 {
				t.Errorf("counted %d version read(s) and %d other request(s), want one of each", gitlab.Asked(), gitlab.Sent())
			}
		})
	}
}

// TestVersionedGitLab_AWriteOnTheVersionPath_IsNoReadOfTheVersion verifies that
// only a GET counts as asking for the version: any other request reaches the
// next handler, wherever it goes.
func TestVersionedGitLab_AWriteOnTheVersionPath_IsNoReadOfTheVersion(t *testing.T) {
	gitlab := &VersionedGitLab{
		VersionStatus: http.StatusOK, VersionBody: `{"version":"19.7.0"}`,
		Next: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }),
	}
	answer := httptest.NewRecorder()
	gitlab.ServeHTTP(answer, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v4/version", http.NoBody))
	if answer.Code != http.StatusTeapot || gitlab.Asked() != 0 || gitlab.Sent() != 1 {
		t.Errorf("answered %d after %d version read(s) and %d other request(s), want the next handler's answer counted as one other", answer.Code, gitlab.Asked(), gitlab.Sent())
	}
}

// TestReleaseCase_AssertHeld_FailsOnWhatTheCaseRulesOut verifies the assertion
// passes on the two outcomes the rule allows and fails on each it rules out,
// over the counts and the error a handler leaves behind.
func TestReleaseCase_AssertHeld_FailsOnWhatTheCaseRulesOut(t *testing.T) {
	reads := ReleaseCase{Reads: true}
	older := ReleaseCase{Reports: "this instance reports 18.9.4-ee"}
	refusal := errors.New("nothing was sent: this instance reports 18.9.4-ee")
	tests := []struct {
		name        string
		released    ReleaseCase
		asked, sent int64
		err         error
		fails       bool
	}{
		{name: "sent where it is read", released: reads, asked: 1, sent: 1},
		{name: "refused where it is not", released: older, asked: 1, err: refusal},
		{name: "the version not read", released: reads, sent: 1, fails: true},
		{name: "the version read twice", released: older, asked: 2, err: refusal, fails: true},
		{name: "not sent where it is read", released: reads, asked: 1, fails: true},
		{name: "refused where it is read", released: reads, asked: 1, sent: 1, err: refusal, fails: true},
		{name: "sent and refused where it is not", released: older, asked: 1, sent: 1, err: refusal, fails: true},
		{name: "no error where it is not", released: older, asked: 1, fails: true},
		{name: "a refusal without what the handler says", released: older, asked: 1, err: errors.New(older.Reports), fails: true},
		{name: "a refusal without what the instance reports", released: older, asked: 1, err: errors.New("nothing was sent"), fails: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gitlab := &VersionedGitLab{}
			gitlab.asked.Store(tt.asked)
			gitlab.sent.Store(tt.sent)
			fakeT := &testing.T{}
			tt.released.AssertHeld(fakeT, gitlab, tt.err, "nothing was sent")
			if fakeT.Failed() != tt.fails {
				t.Errorf("AssertHeld() failed the test = %t, want %t", fakeT.Failed(), tt.fails)
			}
		})
	}
}
