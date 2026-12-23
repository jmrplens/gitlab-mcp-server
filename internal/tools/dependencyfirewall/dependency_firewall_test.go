// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// dependency_firewall_test.go contains unit tests for the Dependency Firewall
// package evaluation handler. Tests use httptest to mock the GitLab API and
// cover the success, validation, and error paths.
package dependencyfirewall

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// evaluatePath is the endpoint the request is asserted against. The project is
// URL-encoded on the wire; net/http hands the handler the decoded path.
const evaluatePath = "/api/v4/projects/group/project/dependency_firewall/evaluate"

// TestFeatureFlag_NamesTheFlagGitLabServesTheAPIBehind pins the feature flag's
// spelling to the literal GitLab uses.
//
// The name is the whole value of the 404 guidance: it is what the caller is
// told to ask an administrator about, and an administrator given a flag that
// does not exist finds nothing and concludes the endpoint is unavailable. Every
// other assertion about it reads FeatureFlag and compares it with text the same
// constant produced, so a typo would move both sides of those comparisons and
// fail nothing. Nothing else in the Go source holds the spelling either: the
// documentation mentions it in prose, which no gate compares with this package.
func TestFeatureFlag_NamesTheFlagGitLabServesTheAPIBehind(t *testing.T) {
	if FeatureFlag != "dependency_firewall_access" {
		t.Errorf("FeatureFlag = %q, want %q (GitLab 19.6, disabled by default)", FeatureFlag, "dependency_firewall_access")
	}
}

// TestEvaluatePackage_BlockedOutcome verifies that a blocked verdict is
// decoded with its reason, and that the request GitLab receives carries the
// method, path and JSON body the API documents.
func TestEvaluatePackage_BlockedOutcome(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		testutil.AssertRequestPath(t, r, evaluatePath)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read body: %v", err)
			testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
			return
		}
		var sent map[string]any
		if err = json.Unmarshal(body, &sent); err != nil {
			t.Errorf("body is not JSON: %v (%s)", err, body)
			testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
			return
		}
		// Checked field by field rather than in a loop: this runs on the
		// server's goroutine, where a subtest cannot be opened.
		if sent["ecosystem"] != "npm" {
			t.Errorf("body[ecosystem] = %v, want npm", sent["ecosystem"])
		}
		if sent["name"] != "lodash" {
			t.Errorf("body[name] = %v, want lodash", sent["name"])
		}
		if sent["version"] != "4.17.15" {
			t.Errorf("body[version] = %v, want 4.17.15", sent["version"])
		}
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"blocked","reason":"Package 'lodash' violates 'deny-mit' policy"}`)
	}))

	out, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
		ProjectID: "group/project",
		Ecosystem: "npm",
		Name:      "lodash",
		Version:   "4.17.15",
	})
	if err != nil {
		t.Fatalf("EvaluatePackage() error = %v", err)
	}
	if out.Outcome != outcomeBlocked {
		t.Errorf("Outcome = %q, want %q", out.Outcome, outcomeBlocked)
	}
	if out.Reason == nil {
		t.Fatal("Reason = nil, want the policy that blocked the package")
	}
	if !strings.Contains(*out.Reason, "deny-mit") {
		t.Errorf("Reason = %q, want the policy name", *out.Reason)
	}
}

// TestEvaluatePackage_AllowedKeepsNullReason verifies that an allowed outcome
// keeps Reason as a nil pointer. GitLab answers null there, and collapsing it
// to an empty string would erase the difference between "no reason given" and
// "the reason was empty".
func TestEvaluatePackage_AllowedKeepsNullReason(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
	}))

	out, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
		ProjectID: "group/project",
		Ecosystem: "pypi",
		Name:      "flask-login",
		Version:   "0.6.3",
	})
	if err != nil {
		t.Fatalf("EvaluatePackage() error = %v", err)
	}
	if out.Outcome != outcomeAllowed {
		t.Errorf("Outcome = %q, want %q", out.Outcome, outcomeAllowed)
	}
	if out.Reason != nil {
		t.Errorf("Reason = %q, want nil", *out.Reason)
	}
}

// TestEvaluatePackage_NormalizesEcosystemCase verifies that an ecosystem given
// in the wrong case is accepted and sent lowercase, which is the only spelling
// GitLab matches.
func TestEvaluatePackage_NormalizesEcosystemCase(t *testing.T) {
	var sentEcosystem string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent map[string]any
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if value, ok := sent["ecosystem"].(string); ok {
			sentEcosystem = value
		}
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
	}))

	if _, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
		ProjectID: "group/project",
		Ecosystem: "  NuGet  ",
		Name:      "Newtonsoft.Json",
		Version:   "13.0.3",
	}); err != nil {
		t.Fatalf("EvaluatePackage() error = %v", err)
	}
	if sentEcosystem != "nuget" {
		t.Errorf("ecosystem sent = %q, want %q", sentEcosystem, "nuget")
	}
}

// TestEvaluatePackage_EveryEcosystemIsAccepted verifies that every ecosystem
// the schema offers passes the handler's validation, so a model can never pick
// a value from the schema that the handler then refuses. Whether the list
// matches client-go's constants is no longer pinned here by naming each one:
// the 1:1 audit's enum rule (make audit-1to1-enums) reads the constants off
// the SDK and holds the served schema to them, so a twelfth constant upstream
// fails that gate instead of passing a hand-written list.
func TestEvaluatePackage_EveryEcosystemIsAccepted(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
	}))

	for _, ecosystem := range Ecosystems {
		t.Run(ecosystem, func(t *testing.T) {
			if _, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
				ProjectID: "group/project",
				Ecosystem: ecosystem,
				Name:      "example",
				Version:   "1.0.0",
			}); err != nil {
				t.Errorf("EvaluatePackage() error = %v", err)
			}
		})
	}
}

// TestEvaluatePackage_ValidationErrors verifies that every required field and
// documented bound is checked before the request leaves, and that the message
// names the offending field.
func TestEvaluatePackage_ValidationErrors(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler called, want validation to fail before the request")
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
	}))

	tests := []struct {
		name    string
		input   EvaluatePackageInput
		wantSub string
	}{
		{
			name:    "missing project_id",
			input:   EvaluatePackageInput{Ecosystem: "npm", Name: "lodash", Version: "1"},
			wantSub: "project_id is required",
		},
		{
			name:    "missing ecosystem",
			input:   EvaluatePackageInput{ProjectID: "1", Name: "lodash", Version: "1"},
			wantSub: "ecosystem is required",
		},
		{
			name:    "unknown ecosystem",
			input:   EvaluatePackageInput{ProjectID: "1", Ecosystem: "deb", Name: "lodash", Version: "1"},
			wantSub: "invalid ecosystem",
		},
		{
			name:    "missing name",
			input:   EvaluatePackageInput{ProjectID: "1", Ecosystem: "npm", Version: "1"},
			wantSub: "name is required",
		},
		{
			name:    "missing version",
			input:   EvaluatePackageInput{ProjectID: "1", Ecosystem: "npm", Name: "lodash"},
			wantSub: "version is required",
		},
		{
			name: "name too long",
			input: EvaluatePackageInput{
				ProjectID: "1", Ecosystem: "npm",
				Name:    strings.Repeat("a", maxCoordinateLength+1),
				Version: "1",
			},
			wantSub: "name must be at most 255 characters",
		},
		{
			name: "version too long",
			input: EvaluatePackageInput{
				ProjectID: "1", Ecosystem: "npm", Name: "lodash",
				Version: strings.Repeat("9", maxCoordinateLength+1),
			},
			wantSub: "version must be at most 255 characters",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := EvaluatePackage(t.Context(), client, tt.input)
			if err == nil {
				t.Fatalf("EvaluatePackage() error = nil, want %q", tt.wantSub)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("EvaluatePackage() error = %q, want it to contain %q", err, tt.wantSub)
			}
		})
	}
}

// TestEvaluatePackage_CoordinateAtTheDocumentedMaximumIsAccepted verifies that
// a name and a version of exactly maxCoordinateLength characters are accepted
// and reach GitLab whole.
//
// The bound is documented as "maximum 255 characters", so 255 is the longest
// value GitLab takes, and the check here exists to name the offending field
// instead of letting the instance answer 400. A guard that refused the
// boundary would refuse a coordinate GitLab accepts, and would say so in a
// message contradicting itself ("must be at most 255 characters, got 255"),
// which a caller cannot act on. The other tests bound the guard only from
// above, with maxCoordinateLength+1, so both sides of the comparison move
// together and the one length that decides between "at most" and "fewer than"
// was never sent.
func TestEvaluatePackage_CoordinateAtTheDocumentedMaximumIsAccepted(t *testing.T) {
	longName := strings.Repeat("a", maxCoordinateLength)
	longVersion := strings.Repeat("9", maxCoordinateLength)

	var sentName, sentVersion string
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var sent map[string]any
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			t.Errorf("decode body: %v", err)
		}
		sentName, _ = sent["name"].(string)
		sentVersion, _ = sent["version"].(string)
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
	}))

	out, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
		ProjectID: "group/project",
		Ecosystem: "npm",
		Name:      longName,
		Version:   longVersion,
	})
	if err != nil {
		t.Fatalf("EvaluatePackage() error = %v, want a %d-character coordinate to be accepted", err, maxCoordinateLength)
	}
	if out.Outcome != outcomeAllowed {
		t.Errorf("Outcome = %q, want %q", out.Outcome, outcomeAllowed)
	}
	if sentName != longName {
		t.Errorf("name sent has %d characters, want the %d the caller passed", len(sentName), len(longName))
	}
	if sentVersion != longVersion {
		t.Errorf("version sent has %d characters, want the %d the caller passed", len(sentVersion), len(longVersion))
	}
}

// TestEvaluatePackage_ForbiddenCarriesTierHint verifies that a 403 explains the
// licensing requirement, which is the likeliest cause of one here.
func TestEvaluatePackage_ForbiddenCarriesTierHint(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusForbidden, `{"message":"403 Forbidden"}`)
	}))

	_, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
		ProjectID: "group/project", Ecosystem: "npm", Name: "lodash", Version: "1",
	})
	if err == nil {
		t.Fatal("EvaluatePackage() error = nil, want a forbidden error")
	}
	if !strings.Contains(err.Error(), "Premium or Ultimate") {
		t.Errorf("EvaluatePackage() error = %q, want the tier hint", err)
	}
}

// TestEvaluatePackage_DocumentedRefusals_CarryTheirHints verifies that each
// refusal the evaluate endpoint documents beside the 404 reaches the caller
// with the hint for its cause, and never with another's.
//
// The 422 is the one that matters: GitLab 19.4 answers it, with the code
// dependency_firewall_not_enforced, for every project the firewall is not
// turned on for once the feature flag is on, which on a self-managed instance
// is every project until an administrator enables the instance setting. The
// generic classification reads a 422 as invalid input, and a caller told that
// changes the package coordinates and asks again forever. The bodies are the
// ones GitLab's render_structured_api_error! writes for the two codes.
func TestEvaluatePackage_DocumentedRefusals_CarryTheirHints(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		want   string
		others []string
	}{
		{
			name:   "422 not enforced names where the firewall is turned on",
			status: http.StatusUnprocessableEntity,
			body:   `{"message":"Dependency Firewall is not enabled for this project.","code":"dependency_firewall_not_enforced"}`,
			want:   notEnforcedHint,
			others: []string{evaluationFailedHint, forbiddenHint},
		},
		{
			name:   "503 evaluation failed says to retry and not to read it as allowed",
			status: http.StatusServiceUnavailable,
			body:   `{"message":"Dependency Firewall evaluation could not be completed.","code":"dependency_firewall_evaluation_failed"}`,
			want:   evaluationFailedHint,
			others: []string{notEnforcedHint, forbiddenHint},
		},
		{
			name:   "403 keeps the tier hint",
			status: http.StatusForbidden,
			body:   `{"message":"403 Forbidden"}`,
			want:   forbiddenHint,
			others: []string{notEnforcedHint, evaluationFailedHint},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				testutil.RespondJSON(w, tc.status, tc.body)
			}))

			_, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
				ProjectID: "group/project", Ecosystem: "npm", Name: "lodash", Version: "4.17.15",
			})
			if err == nil {
				t.Fatalf("EvaluatePackage() error = nil, want the %d refusal", tc.status)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("EvaluatePackage() error = %q, want the hint %q", err, tc.want)
			}
			for _, other := range tc.others {
				if strings.Contains(err.Error(), other) {
					t.Errorf("EvaluatePackage() error = %q carries the hint %q, which answers another refusal", err, other)
				}
			}
		})
	}
}

// TestEvaluatePackage_NotFoundIsReturnedAsError verifies the handler itself
// still fails on a 404. Turning that into guidance is the action route's job,
// and doing it here as well would leave the typed handler unable to report a
// missing project at all.
func TestEvaluatePackage_NotFoundIsReturnedAsError(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		testutil.RespondJSON(w, http.StatusNotFound, `{"message":"404 Project Not Found"}`)
	}))

	_, err := EvaluatePackage(t.Context(), client, EvaluatePackageInput{
		ProjectID: "group/project", Ecosystem: "npm", Name: "lodash", Version: "1",
	})
	if err == nil {
		t.Fatal("EvaluatePackage() error = nil, want a not-found error")
	}
}

// TestEvaluatePackage_CanceledContext verifies the handler gives up before
// issuing a request when the caller has already gone away.
func TestEvaluatePackage_CanceledContext(t *testing.T) {
	client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("handler called, want the canceled context to short-circuit")
		testutil.RespondJSON(w, http.StatusOK, `{"outcome":"allowed","reason":null}`)
	}))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := EvaluatePackage(ctx, client, EvaluatePackageInput{
		ProjectID: "group/project", Ecosystem: "npm", Name: "lodash", Version: "1",
	}); err == nil {
		t.Fatal("EvaluatePackage() error = nil, want the canceled context")
	}
}

// TestEvaluatePackage_Operation_IsSentAsGiven verifies that the operation
// judged reaches the body in GitLab's spelling, that leaving it out sends
// none, and that a value GitLab does not judge is refused before any request.
func TestEvaluatePackage_Operation_IsSentAsGiven(t *testing.T) {
	input := EvaluatePackageInput{ProjectID: "42", Ecosystem: "npm", Name: "lodash", Version: "4.17.15"}
	for _, tc := range []struct{ name, operation, want string }{
		{"upload", " Upload ", `"upload"`},
		{"left out", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, writes := testutil.RecordWrites(t, `{}`, `{"outcome":"allowed","reason":null}`)
			asked := input
			asked.Operation = tc.operation
			if _, err := EvaluatePackage(t.Context(), client, asked); err != nil {
				t.Fatalf("EvaluatePackage() error: %v", err)
			}
			if got, sent := writes.Member("operation"); got != tc.want || sent != (tc.want != "") {
				t.Errorf("operation = %s (sent %v), want %q", got, sent, tc.want)
			}
		})
	}
	t.Run("unknown", func(t *testing.T) {
		client := testutil.NewTestClient(t, testutil.ForbiddenHandler(t))
		asked := input
		asked.Operation = "delete"
		if _, err := EvaluatePackage(t.Context(), client, asked); err == nil || !strings.Contains(err.Error(), "operation") || !strings.Contains(err.Error(), "download") {
			t.Errorf("EvaluatePackage() error = %v, want the operations GitLab judges", err)
		}
	})
}
