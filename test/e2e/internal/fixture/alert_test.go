// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// alert_test.go pins the one piece of the alert seeder that is not a call to
// GitLab: reading the IID out of the notify response, since a body that names
// no alert would otherwise leave the metric image scenario standing on a zero.

package fixture

import (
	"net/http"
	"strings"
	"testing"
)

// alertIntegration is the integration answer the alert builder's tests script:
// a notify address on the stub itself, so the alert the builder fires lands on
// the script, and the token it must carry.
func alertIntegration(stub *stubGitLab) string {
	return `{"data":{"httpIntegrationCreate":{"integration":{"url":"` + stub.server.URL +
		`/api/v4/alerts/notify.json","token":"alert-token"},"errors":[]}}}`
}

// TestSeedAlert_Fired_ReturnsTheIIDOfTheAlertGitLabCreated drives the whole
// builder against the stub: the integration made on the project, one alert
// fired at its address with its token, and the IID the notify answered.
func TestSeedAlert_Fired_ReturnsTheIIDOfTheAlertGitLabCreated(t *testing.T) {
	stub, e := detachedStub(t)
	stub.configure(func() { stub.graphqlAnswers = []string{alertIntegration(stub)} })
	stub.answers(http.MethodPost, "/api/v4/alerts/notify.json", stubOK([]any{map[string]any{"iid": 4}}))

	if got := SeedAlert(e, Project{Path: "group/proj"}); got != 4 {
		t.Errorf("SeedAlert() = %d, want the IID the notify answered", got)
	}
	requireSent(t, stub, "POST /api/v4/alerts/notify.json")
	if title := stub.recordedRequests()[0].Body["title"]; title != "E2E metric image alert" {
		t.Errorf("the alert was fired as %v, want the fixture's alert", title)
	}
	stub.configure(func() {
		if path := stub.graphqlVariables[0]["path"]; path != "group/proj" {
			t.Errorf("the integration was made on %v, want the project", path)
		}
	})
}

// TestParseAlertIID_ReadsTheOneAlertOrRefuses checks the notify parser on the
// answer GitLab gives and on the shapes it must refuse: an empty list, more
// than one alert, and an alert with no IID.
func TestParseAlertIID_ReadsTheOneAlertOrRefuses(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		want    int64
		refused string
	}{
		{name: "one alert", payload: `[{"iid":12}]`, want: 12},
		{name: "no alert", payload: `[]`, refused: "exactly one"},
		{name: "two alerts", payload: `[{"iid":1},{"iid":2}]`, refused: "exactly one"},
		{name: "no iid", payload: `[{"title":"x"}]`, refused: "exactly one"},
		{name: "not an array", payload: `{"iid":1}`, refused: "decoding"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got, err := parseAlertIID([]byte(testCase.payload))
			if testCase.refused != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.refused) {
					t.Fatalf("parseAlertIID(%q) = %d, %v; want an error mentioning %q", testCase.payload, got, err, testCase.refused)
				}
				return
			}
			if err != nil || got != testCase.want {
				t.Errorf("parseAlertIID(%q) = %d, %v; want %d", testCase.payload, got, err, testCase.want)
			}
		})
	}
}
