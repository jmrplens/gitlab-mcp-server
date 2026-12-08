// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tenancy

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// specRequirementIDs is every requirement the register answers, written out
// rather than generated, so that a requirement added and forgotten in the
// register, or the reverse, fails here by name. The list taken when the
// register landed is one ID per decision and per-request bound the code held
// at cb6379f53, END-005 among them, which the register's gate surfaced as it
// landed; a limit added later adds its ID here in the change that adds its
// row.
var specRequirementIDs = []string{
	"IDN-001", "IDN-002", "IDN-003", "IDN-004", "IDN-005", "IDN-006", "IDN-007",
	"IDN-008", "IDN-009", "IDN-010", "IDN-011", "IDN-012", "IDN-013", "IDN-014",
	"ADM-001", "ADM-002", "ADM-003", "ADM-004", "ADM-005", "ADM-006", "ADM-007",
	"ADM-008", "ADM-009", "ADM-010", "ADM-011", "ADM-012", "ADM-013", "ADM-014",
	"ADM-015",
	"AUB-001", "AUB-002", "AUB-003", "AUB-004", "AUB-005", "AUB-006",
	"RTC-001", "RTC-002", "RTC-003", "RTC-004", "RTC-005", "RTC-006", "RTC-007",
	"RTC-008",
	"HLD-001", "HLD-002", "HLD-003", "HLD-004", "HLD-005", "HLD-006", "HLD-007",
	"HLD-008", "HLD-009", "HLD-010", "HLD-011",
	"POL-001", "POL-002", "POL-003", "POL-004", "POL-005", "POL-006", "POL-007",
	"POL-008", "POL-009",
	"AUT-001", "AUT-002", "AUT-003", "AUT-004", "AUT-005", "AUT-006", "AUT-007",
	"AUT-008", "AUT-009", "AUT-010",
	"DST-001", "DST-002", "DST-003",
	"END-001", "END-002", "END-003", "END-004", "END-005",
	"RQB-001", "RQB-002", "RQB-003", "RQB-004", "RQB-005", "RQB-006", "RQB-007",
	"RQB-008", "RQB-009", "RQB-010", "RQB-011", "RQB-012", "RQB-013", "RQB-014",
	"RQB-015", "RQB-016",
}

// TestDecisions_EveryRequirementHasOneRow holds the register to the
// specification's requirements one for one: each has exactly one row, and
// there is no row the specification does not know.
func TestDecisions_EveryRequirementHasOneRow(t *testing.T) {
	counts := map[string]int{}
	for _, d := range Decisions() {
		counts[d.ID]++
	}
	for _, id := range specRequirementIDs {
		t.Run(id, func(t *testing.T) {
			if counts[id] != 1 {
				t.Errorf("%s has %d rows, want exactly one", id, counts[id])
			}
		})
	}
	if len(counts) != len(specRequirementIDs) {
		t.Errorf("the register declares %d requirements and the specification has %d", len(counts), len(specRequirementIDs))
	}
	if got := strings.Join(requirementIDs(), ","); got != strings.Join(specRequirementIDs, ",") {
		t.Errorf("requirementIDs() = %s\nwant %s", got, strings.Join(specRequirementIDs, ","))
	}
}

// TestDecisions_ValidateIsNil is the register's own verdict on itself: every
// row meets the invariants, or carries the finding that records why not.
func TestDecisions_ValidateIsNil(t *testing.T) {
	if err := Validate(Decisions()); err != nil {
		t.Errorf("Validate(Decisions()) =\n%v", err)
	}
}

// TestDecisions_AreGroupedByQuestion holds the order Decisions promises: the
// families by the question they answer, the request bounds last.
func TestDecisions_AreGroupedByQuestion(t *testing.T) {
	var last Question
	sawBound := false
	for _, d := range Decisions() {
		if d.Disposition == RequestBound {
			sawBound = true
			continue
		}
		if sawBound {
			t.Errorf("%s follows a request bound", d.ID)
		}
		if d.Question < last {
			t.Errorf("%s answers question %d after question %d", d.ID, d.Question, last)
		}
		last = d.Question
	}
}

// TestDecisions_DispositionCounts pins how many rows the register holds of
// each disposition in this layer: RTC-004 is promoted to MeterFor, and POL-003
// to Busy. ADM-014, the verification ceiling issue 950 added, is the
// twenty-ninth valued row, HLD-011, the held-request ceiling issue 951 added,
// the thirtieth, and HLD-010, the session ceiling the same issue put in place
// of the decision by absence that row used to record, the thirty-first, which
// is also why there was one ruled row fewer. AUT-007, the actions issue 952
// withholds from a fine-grained session, is the thirty-fifth ruled row, and
// AUT-008, what such a session's grant does not reach, the thirty-sixth;
// RQB-011, the bounds on reading that grant, is the eleventh request bound,
// and RQB-012, the pages the latest-pipeline fallback reads, which the
// latest_pipeline resource runs on every poll of a watch (issue 1242), the
// twelfth. AUB-006, the /48 aggregate issue 954 added, is the thirty-second
// valued row, and RTC-008, the discovery documents' bucket issue 1053 added,
// the thirty-third. IDN-014, whether the tool name and the action are
// dimensions of telemetry's metrics, which issue 957 gave a row so that its
// variable and its malformed value are held as every setting's are, is the
// thirty-seventh ruled row. RQB-013 bounds advisory merge request diff searches
// and is the thirteenth request bound. AUT-009, the actions GitLab refuses to
// an OAuth access token on every way (issue 1238), is the thirty-ninth ruled
// row. RQB-014, the requests one orbit.schema or orbit.tools call sends while
// it follows a cursor (maxSchemaPages, maxToolPages), is the fourteenth
// request bound, and RQB-015, what one request writes into the operator's
// telemetry (the caller's tracestate, an HTTP method the conventions do not
// name and an exported log attribute), the fifteenth (issue 1717). RQB-016,
// the rereads one failed transfer's reason lookup sends
// (transferReasonRereads), is the sixteenth.
func TestDecisions_DispositionCounts(t *testing.T) {
	counts := map[Disposition]int{}
	for _, d := range Decisions() {
		counts[d.Disposition]++
	}
	for _, tc := range []struct {
		name        string
		disposition Disposition
		want        int
	}{
		{"valued", Valued, 34},
		{"ruled", Ruled, 39},
		{"promoted", Promoted, 2},
		{"mechanism", Mechanism, 6},
		{"request-bound", RequestBound, 16},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if counts[tc.disposition] != tc.want {
				t.Errorf("%d rows, want %d", counts[tc.disposition], tc.want)
			}
		})
	}
}

// TestDecisions_OrbitReads_DeclareWhatTheyRefuseBeforeARequest pins the bounds
// the Orbit reads of issues 1209, 1586 and 1587 refuse a call past before they
// send anything, each a decision of this server even where it copies GitLab's
// number (decided on issue 1209, 2026-11-21): the search, the results and the
// results of one scope of orbit.grep and the scopes it names, the one token of
// orbit.context and the command names of orbit.command_list. None of the new
// reads follows a cursor, so RQB-014 keeps the two it bounds.
func TestDecisions_OrbitReads_DeclareWhatTheyRefuseBeforeARequest(t *testing.T) {
	for _, tc := range []struct {
		row, name string
	}{
		{"RQB-010", "maxGrepSearchBytes"},
		{"RQB-010", "maxGrepLimit"},
		{"RQB-010", "maxGrepPerScope"},
		{"RQB-010", "maxGrepScopes"},
		{"RQB-010", "maxContextTokens"},
		{"RQB-010", "maxCommandNames"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, ok := Lookup(tc.row)
			if !ok {
				t.Fatalf("%s has no row", tc.row)
			}
			if !slices.Contains(d.Sites, enforce("internal/tools/orbit", tc.name)) {
				t.Errorf("%s does not declare internal/tools/orbit.%s as an Enforce site", tc.row, tc.name)
			}
		})
	}
}

// TestDecisions_RequestBounds_DeclareTheBoundsCheckTenancyCouldNotSee pins
// the row each bound issue 1717 found undeclared is an Enforce site of. None
// of their packages held a site of a row that is not a request bound, so the
// gate's rule on names that read as a limit never looked there and reported
// nothing: what one action's output or one resource read carries is RQB-010,
// the requests an Orbit read sends following a cursor RQB-014, and what one
// request writes into the operator's telemetry RQB-015. The bounds of a
// pipeline's test report (issue 1718) are pinned here too, because their
// package holds only request-bound sites and the gate cannot see them either.
func TestDecisions_RequestBounds_DeclareTheBoundsCheckTenancyCouldNotSee(t *testing.T) {
	for _, tc := range []struct {
		row, pkg, name string
	}{
		{"RQB-010", "internal/tools/mrchanges", "diffBudgetBytes"},
		{"RQB-010", "internal/tools/jobs", "traceWindowBytes"},
		{"RQB-010", "internal/tools/search", "maxContextLines"},
		{"RQB-010", "internal/tools/waitpoll", "transferReasonMaxRunes"},
		{"RQB-010", "internal/resources", "fileBlobMaxBytes"},
		{"RQB-010", "internal/tools/pipelines", "maxSuiteTestCases"},
		{"RQB-010", "internal/tools/pipelines", "maxReportTestCases"},
		{"RQB-010", "internal/tools/pipelines", "maxTestCaseOutputBytes"},
		{"RQB-010", "internal/tools/pipelines", "maxTestCaseFieldBytes"},
		{"RQB-010", "internal/tools/pipelines", "maxSuiteErrorBytes"},
		{"RQB-010", "internal/tools/pipelines", "maxMarkdownFailingCases"},
		{"RQB-010", "internal/tools/pipelines", "maxMarkdownCaseOutputBytes"},
		{"RQB-014", "internal/tools/orbit", "maxSchemaPages"},
		{"RQB-014", "internal/tools/orbit", "maxToolPages"},
		{"RQB-015", "internal/mcpotel", "maxTraceStateBytes"},
		{"RQB-015", "internal/mcpotel", "maxOriginalMethod"},
		{"RQB-015", "internal/telemetry", "maxExportedAttrValue"},
		{"RQB-016", "internal/tools/waitpoll", "transferReasonRereads"},
	} {
		t.Run(tc.pkg+"."+tc.name, func(t *testing.T) {
			d, ok := Lookup(tc.row)
			if !ok {
				t.Fatalf("%s has no row", tc.row)
			}
			if !slices.Contains(d.Sites, enforce(tc.pkg, tc.name)) {
				t.Errorf("%s does not declare %s.%s as an Enforce site", tc.row, tc.pkg, tc.name)
			}
		})
	}
}

// TestDecisions_FunctionsNameThePromotedRules pins which rows name a register
// function: the five rows of the method meter name MeterFor, and so does
// HLD-011, which counts the methods it meters to an upstream; POL-003 names
// Busy, the three authentication budgets name the switch that says whether
// each is on, AUT-008 names CoverableAt, what one scope of a fine-grained
// token's grant covers, and every other row names none.
func TestDecisions_FunctionsNameThePromotedRules(t *testing.T) {
	want := map[string]string{
		"RTC-001": "MeterFor",
		"RTC-002": "MeterFor",
		"RTC-003": "MeterFor",
		"RTC-004": "MeterFor",
		"RTC-007": "MeterFor",
		"HLD-011": "MeterFor",
		"POL-003": "Busy",
		"AUB-001": "BudgetOn",
		"AUB-002": "TransportSourceBudgetOn",
		"AUB-003": "EscalationOn",
		"AUT-008": "CoverableAt",
	}
	for _, d := range Decisions() {
		t.Run(d.ID, func(t *testing.T) {
			if got := strings.Join(d.Functions, ","); got != want[d.ID] {
				t.Errorf("%s names functions %q, want %q", d.ID, got, want[d.ID])
			}
		})
	}
}

// TestDecisions_ListingBucket_HasAProcessPartnerThatFollowsIt pins what issue
// 951 decided for tools/list: the per-entry bucket has a partner keyed on the
// process that no operator can change, the partner follows the row it
// partners, so it is off where that row is, by the decision that says so, and
// it refuses with that row's own refusal, so no caller is told that other
// callers are listing (INV-019). Neither row carries F-03 any longer, since
// the departure it recorded is answered. The finding itself stays in the
// register's list, filed as issue 951's.
func TestDecisions_ListingBucket_HasAProcessPartnerThatFollowsIt(t *testing.T) {
	entry, _ := Lookup("RTC-003")
	process, _ := Lookup("RTC-007")
	if entry.Partner != "RTC-007" || entry.Carries("F-03") {
		t.Errorf("RTC-003: partner %q, carries F-03 %v; want partner RTC-007 and no F-03", entry.Partner, entry.Carries("F-03"))
	}
	if process.Key != KeyProcess || process.Source != Constant || !process.ProtectsProcess {
		t.Errorf("RTC-007: key %s, source %d, protects the process %v; want a constant on the process",
			process.Key, process.Source, process.ProtectsProcess)
	}
	if process.OffWith != "RTC-003" || process.OffWithBy != "issue 951" || !slices.Contains(process.Decided, "issue 951") ||
		process.Carries("F-03") {
		t.Errorf("RTC-007: off with %q by %q, decided %v, carries F-03 %v; want it off with RTC-003 by issue 951's decision",
			process.OffWith, process.OffWithBy, process.Decided, process.Carries("F-03"))
	}
	if refusal := process.Refusals[0]; refusal.At != entry.Refusals[0].At {
		t.Errorf("RTC-007 refuses at %v, RTC-003 at %v; want the same refusal, so a caller is not told others are listing",
			refusal.At, entry.Refusals[0].At)
	}
	if process.AtCapacity != RefuseNewcomer {
		t.Errorf("RTC-007 at capacity: %d, want it to refuse the newcomer and take nothing across keys", process.AtCapacity)
	}
	if FindingIssue("F-03") != 951 {
		t.Errorf("F-03 is filed as issue %d, want it kept as issue 951's", FindingIssue("F-03"))
	}
}

// TestDecisions_HeldRequests_AreBoundedOnTheProcessByIssue951 pins what issue
// 951 decided for the calls the process holds open: a ceiling keyed on the
// process that no operator sets, derived from the process's descriptor limit
// and nothing else, so no memory cap, and standing alone with no
// per-credential partner, refusing the newcomer on every channel its methods
// carry with words that say to retry later and charge nothing, and existing
// only over HTTP. Its gate refusal holds in both eras, since it answers a POST of
// 2026-07-28 and a POST that would open a stateful session with no slot left
// for its standalone stream, which only an earlier revision sends. Its in-band
// refusal says what the gate's says, that the server cannot serve the call
// right now, so it carries the gate's -50300 rather than 429's code (issue
// 956).
func TestDecisions_HeldRequests_AreBoundedOnTheProcessByIssue951(t *testing.T) {
	held, _ := Lookup("HLD-011")
	if !heldIsDecidedByIssue951(held) {
		t.Errorf("HLD-011: key %s, stdio %s, source %d, protects the process %v, partner %q, at capacity %d, "+
			"decided %v, findings %v, functions %v; want a derived value on the process alone, over HTTP only, "+
			"refusing the newcomer, decided by issue 951, carrying no finding and counting what MeterFor meters",
			held.Key, held.StdioKey, held.Source, held.ProtectsProcess, held.Partner, held.AtCapacity,
			held.Decided, held.Findings, held.Functions)
	}
	descriptors := []string{"HeldRequestDescriptors", "DescriptorSpareDivisor", "FallbackDescriptorLimit"}
	if !slices.Equal(held.Values, descriptors) {
		t.Errorf("HLD-011 values %v, want %v alone: issue 951 decided the server keeps no memory cap, "+
			"so the ceiling is sized from descriptors and the memory limit the process runs under bounds memory", held.Values, descriptors)
	}
	want := []struct {
		channel Channel
		code    int
		status  int
		retry   RetryAfter
	}{
		{Gate, CodeUnavailable, 503, RetryAfterFixed},
		{ToolError, 0, 0, RetryAfterNone},
		{RPC, CodeUnavailable, 0, RetryAfterNone},
		{EmptyCompletion, 0, 0, RetryAfterNone},
	}
	if len(held.Refusals) != len(want) {
		t.Fatalf("HLD-011 declares %d refusals, want %d", len(held.Refusals), len(want))
	}
	for i, w := range want {
		t.Run(w.channel.String(), func(t *testing.T) {
			r := held.Refusals[i]
			if r.Channel != w.channel || r.Code != w.code || r.Status != w.status || r.RetryAfter != w.retry ||
				r.Answer != RetryLater || len(r.Charged) != 0 {
				t.Errorf("HLD-011 refuses with %+v; want channel %s, code %d, status %d, retry later, charging nothing",
					r, w.channel, w.code, w.status)
			}
			if w.channel != EmptyCompletion && r.Prefix != "This server is busy." {
				t.Errorf("prefix %q, want words that name no bound", r.Prefix)
			}
		})
	}
	if gate := held.Refusals[0]; gate.Era != EraAny {
		t.Errorf("HLD-011's gate refusal holds in era %d, want both: a modern POST and a POST opening a stateful session", gate.Era)
	}
}

// TestDecisions_StatefulSessions_AreBoundedOnTheProcessByIssue951 pins what
// issue 951 decided for the stateful sessions, the half of F-31 HLD-011 left:
// HLD-010 is no longer the decision by absence that carried the finding but a
// ceiling of the same shape as HLD-011's, derived from it by the one value it
// names, refusing the newcomer in the gate with HLD-011's own refusal in the
// only era that has sessions, charging nothing: a POST of 2026-07-28 is left to
// the SDK, which closes its session with it. The owner records the sessions
// grow (IDN-010) carry the finding no longer either, since a session past the
// ceiling is refused before it is recorded, and no row carries F-31 now while
// it stays filed as issue 951's. No per-credential ceiling stands beside it,
// which issue 951 decided because a number on a credential multiplies with
// every token a caller mints, and no fixed cap stands beside its one value.
func TestDecisions_StatefulSessions_AreBoundedOnTheProcessByIssue951(t *testing.T) {
	sessions, _ := Lookup("HLD-010")
	held, _ := Lookup("HLD-011")
	if !heldIsDecidedByIssue951(withFunctions(sessions, held.Functions)) || len(sessions.Functions) != 0 {
		t.Errorf("HLD-010: key %s, stdio %s, source %d, protects the process %v, partner %q, at capacity %d, "+
			"decided %v, findings %v, functions %v; want HLD-011's shape, naming no function",
			sessions.Key, sessions.StdioKey, sessions.Source, sessions.ProtectsProcess, sessions.Partner,
			sessions.AtCapacity, sessions.Decided, sessions.Findings, sessions.Functions)
	}
	if !slices.Equal(sessions.Values, []string{"SessionHeldDivisor"}) || sessions.Disposition != Valued {
		t.Errorf("HLD-010 values %v, disposition %d; want SessionHeldDivisor alone, valued", sessions.Values, sessions.Disposition)
	}
	if len(sessions.Refusals) != 1 {
		t.Fatalf("HLD-010 declares %d refusals, want 1", len(sessions.Refusals))
	}
	refusal, gate := sessions.Refusals[0], held.Refusals[0]
	if refusal.Era != EraLegacy || refusal.Channel != gate.Channel || refusal.Code != gate.Code ||
		refusal.Status != gate.Status || refusal.RetryAfter != gate.RetryAfter || refusal.Prefix != gate.Prefix ||
		refusal.At != gate.At || len(refusal.Charged) != 0 {
		t.Errorf("HLD-010 refuses with %+v; want HLD-011's gate refusal %+v, in the era that has sessions", refusal, gate)
	}
	owners, _ := Lookup("IDN-010")
	if owners.Carries("F-31") || owners.AtCapacity != RefuseNewcomer || !slices.Contains(owners.Decided, "issue 951") {
		t.Errorf("IDN-010: findings %v, at capacity %d, decided %v; want no finding, the newcomer refused, "+
			"and issue 951 recorded", owners.Findings, owners.AtCapacity, owners.Decided)
	}
	for _, d := range Decisions() {
		t.Run(d.ID, func(t *testing.T) {
			if d.Carries("F-31") {
				t.Errorf("%s still carries F-31, which issue 951 answered", d.ID)
			}
		})
	}
	if FindingIssue("F-31") != 951 {
		t.Errorf("F-31 is filed as issue %d, want it kept as issue 951's", FindingIssue("F-31"))
	}
}

// TestDecisions_Initialize_StaysUnmeteredByIssue951 pins the other half of
// what issue 951 decided for the stateful sessions: initialize stays charged to
// no bucket (RTC-004) once HLD-010 bounds the sessions it opens, since a price
// in the opener's own rate would sit on a key a caller can mint and multiply
// with every token it mints, and the row records that decision.
func TestDecisions_Initialize_StaysUnmeteredByIssue951(t *testing.T) {
	unmetered, _ := Lookup("RTC-004")
	if !slices.Contains(unmetered.Decided, "issue 951") {
		t.Errorf("RTC-004 decided %v, want issue 951 recorded", unmetered.Decided)
	}
	if meter := MeterFor("initialize"); meter != Unmetered {
		t.Errorf("MeterFor(initialize) = %d, want Unmetered", meter)
	}
}

// withFunctions is d naming the register functions given, so a row that names
// none can be held to a predicate written for one that does.
func withFunctions(d Decision, functions []string) Decision {
	d.Functions = functions
	return d
}

// heldIsDecidedByIssue951 reports whether HLD-011 has the shape issue 951
// decided for it: a value derived on the process alone, with no per-credential
// partner (a credential is a key a caller can mint, so a number on it
// multiplies with every token the caller mints), over HTTP only, refusing the
// newcomer, carrying no finding and counting what MeterFor meters to an
// upstream.
func heldIsDecidedByIssue951(held Decision) bool {
	return held.Key == KeyProcess && held.StdioKey == KeyNone && held.Source == Derived && held.ProtectsProcess &&
		held.Partner == "" && held.AtCapacity == RefuseNewcomer && slices.Contains(held.Decided, "issue 951") &&
		len(held.Findings) == 0 && slices.Equal(held.Functions, []string{"MeterFor"})
}

// TestDecisions_AuthenticationKeys_AreDecidedByIssue954 pins what issue 954
// decided for the keys before admission. The address (IDN-004) and the
// transport source (IDN-005) are derived at budgetKey, the whole IPv4 address
// or the IPv6 /64, and the budgets keyed on them (AUB-001 to AUB-003) record
// the decision and carry F-14 and F-25 no longer, nor F-34 on the two that
// carried it, which issue 958 answered when a zero failure window stopped
// switching the distinct-credential budget off. AUB-006 is the /48 aggregate
// the decision added: a constant on a key of its own, charged with the refused
// credentials the distinct-credential budget is charged with, refused in the
// words every budget refuses with, its zero not an operator's to set, and its
// table capped with the others by AUB-004. Both findings stay in the
// register's list, filed as issue 954's.
func TestDecisions_AuthenticationKeys_AreDecidedByIssue954(t *testing.T) {
	for _, id := range []string{"IDN-004", "IDN-005", "AUB-001", "AUB-002", "AUB-003", "AUB-006"} {
		t.Run(id, func(t *testing.T) {
			d, _ := Lookup(id)
			if !slices.Contains(d.Decided, "issue 954") || d.Carries("F-14") || d.Carries("F-25") {
				t.Errorf("%s: decided %v, findings %v; want issue 954 recorded and neither F-14 nor F-25 carried", id, d.Decided, d.Findings)
			}
		})
	}
	for _, id := range []string{"IDN-004", "IDN-005"} {
		t.Run(id+" derives at budgetKey", func(t *testing.T) {
			d, _ := Lookup(id)
			if !slices.Contains(d.Sites, derive(pkgServer, "budgetKey")) {
				t.Errorf("%s declares %v, want budgetKey among its derivations", id, d.Sites)
			}
		})
	}
	for _, id := range []string{"AUB-001", "AUB-003"} {
		t.Run(id+" carries no finding", func(t *testing.T) {
			if d, _ := Lookup(id); len(d.Findings) != 0 || d.OffWith != "" || !slices.Contains(d.Decided, "issue 958") {
				t.Errorf("%s carries %v, follows %q off and records %v; want no finding, no row it follows off, "+
					"and issue 958, which answered the F-34 it carried", id, d.Findings, d.OffWith, d.Decided)
			}
		})
	}
	for _, finding := range []string{"F-14", "F-25"} {
		t.Run(finding, func(t *testing.T) {
			if FindingIssue(finding) != 954 {
				t.Errorf("%s is filed as issue %d, want it kept as issue 954's", finding, FindingIssue(finding))
			}
		})
	}
}

// TestDecisions_TransportSourcePairs_AreBoundedByIssue982 pins what issue 982
// decided for the record AUB-002 keeps of the (source, key) pairs it charged, a
// table keyed on two values a caller mints. It says what it does at its bound
// rather than carrying F-35: a source at its limit's worth of pairs reclaims its
// own oldest for a fresh key, and a source the limiter did not record is given
// no place, and the sites that keep and reclaim a pair and forget the sources
// with none live are declared, with the alias of AUB-004's value the last of
// them reads. It carries no finding: F-16, issue 958's, left it when the
// fallback of its window to the default was written once, and F-35 stays in
// the register's list, filed as issue 982's.
func TestDecisions_TransportSourcePairs_AreBoundedByIssue982(t *testing.T) {
	d, _ := Lookup("AUB-002")
	if !d.Table || d.AtCapacity != ReclaimOwnThenRefuse || !slices.Contains(d.Decided, "issue 982") {
		t.Errorf("AUB-002: table %v, at capacity %d, decided %v; want a table that reclaims its own key's holding, by issue 982",
			d.Table, d.AtCapacity, d.Decided)
	}
	if len(d.Findings) != 0 {
		t.Errorf("AUB-002 carries %v, want no finding: F-35 and F-16 are answered", d.Findings)
	}
	for _, name := range []string{
		"transportBudget.charge", "transportBudget.keepLocked",
		"transportBudget.forgetLapsedSourcesLocked", "transportBudget.reclaimOldestLocked",
	} {
		t.Run(name, func(t *testing.T) {
			if !slices.Contains(d.Sites, enforce(pkgServer, name)) {
				t.Errorf("AUB-002 declares %v, want %s among its enforcing sites", d.Sites, name)
			}
		})
	}
	// The sources the budget indexes before it forgets those with no live
	// pair are the ceiling of its limiter's table, read where AUB-004 says.
	capped, _ := Lookup("AUB-004")
	if !slices.Contains(capped.Sites, alias(pkgServer, "transportTrackedSources", "AuthTrackedSources")) {
		t.Errorf("AUB-004 declares %v, want the transport-source budget's alias of its value among them", capped.Sites)
	}
	if FindingIssue("F-35") != 982 {
		t.Errorf("F-35 is filed as issue %d, want it kept as issue 982's", FindingIssue("F-35"))
	}
}

// TestDecisions_NetworkAggregate_IsTheConstantIssue954Added pins AUB-006, the
// /48 aggregate the decision added: a constant on a key of its own, which no
// operator sets or switches off, minted as an address is, charged with the
// refused credentials the distinct-credential budget is charged with and with
// nothing else (each charged failure's refusal names it exactly when the
// failure is a refused credential), and its table capped with the others by
// AUB-004.
func TestDecisions_NetworkAggregate_IsTheConstantIssue954Added(t *testing.T) {
	aggregate, _ := Lookup("AUB-006")
	if !slices.Equal(aggregate.Values, []string{"AuthNetworkFailingPrefixes"}) || aggregate.Source != Constant ||
		aggregate.Zero != ZeroNotApplicable || aggregate.OffWith != "" || len(aggregate.Functions) != 0 {
		t.Errorf("AUB-006: values %v, source %d, zero %d, off with %q, functions %v; "+
			"want the register constant alone, which no operator sets or switches off",
			aggregate.Values, aggregate.Source, aggregate.Zero, aggregate.OffWith, aggregate.Functions)
	}
	if aggregate.Key != KeyNetwork || aggregate.Key.MintCost() != MintAddress || aggregate.Key.Axis() != AxisPreAdmission {
		t.Errorf("AUB-006 is keyed on %s, minted at %d on axis %d; want the network before admission, minted as an address",
			aggregate.Key, aggregate.Key.MintCost(), aggregate.Key.Axis())
	}
	for _, f := range Failures() {
		t.Run(f.At.Name+":"+f.Kind, func(t *testing.T) {
			want := f.Charged && f.Kind != "missing-credential"
			if got := chargesTheAggregate(f); got != want {
				t.Errorf("charged to AUB-006: %v, want %v: the aggregate counts a refused credential and nothing else", got, want)
			}
		})
	}
	capped, _ := Lookup("AUB-004")
	if !strings.Contains(capped.Resource, "/48") {
		t.Errorf("AUB-004 caps %q, want the /48 table named among the tables its one value caps", capped.Resource)
	}
}

// TestDecisions_DiscoveryDocuments_AreBoundedPerAddressByIssue1053 pins what
// issue 1053 decided for the three documents this server publishes without a
// credential, the SEP-2127 card, the legacy enumerating card and the RFC 9728
// metadata: one bucket per client address for the three, keyed as the
// authentication budgets key an address (an IPv6 one by its /64), and over
// HTTP alone. The operator sets it through a flag and a variable each for its
// rate and its burst, a value that does not parse refuses startup, and zero
// switches it off, for a deployment whose proxy already limits these paths.
// Its table keeps a bounded number of addresses, and a new one past it takes
// the place of the one used least recently: what is dropped is a record
// against its own address, which starts again with a full bucket, never a
// holding taken from it. Its refusal is a gate 429 whose Retry-After is a
// register constant, charged to no budget. And it stands with no process
// partner, by the decision F-36 records as a departure from INV-004: a
// bucket the whole process shares would let a flood from many addresses deny
// discovery to every caller.
func TestDecisions_DiscoveryDocuments_AreBoundedPerAddressByIssue1053(t *testing.T) {
	d, ok := Lookup("RTC-008")
	if !ok {
		t.Fatal("RTC-008 names no row")
	}
	got, want := discoveryShapeOf(d), discoveryShape{
		kind: Rate, key: KeyAddress, stdio: KeyNone, class: ClassA,
		source: Configurable, malformed: RefuseStartup, zero: ZeroOff,
		flags:  "--discovery-rate-limit-rps,--discovery-rate-limit-burst",
		envs:   "GITLAB_MCP_DISCOVERY_RATE_LIMIT_RPS,GITLAB_MCP_DISCOVERY_RATE_LIMIT_BURST",
		config: "DiscoveryRateLimitRPS,DiscoveryRateLimitBurst",
		values: "DiscoveryRate,DiscoveryBurst,DiscoveryRateMax,DiscoveryBurstMax,DiscoveryTrackedAddresses,DiscoveryRetryAfter",
		table:  true, capacity: EvictOldest,
		protects: true, findings: "F-36", decided: "issue 1053",
	}
	if got != want {
		t.Errorf("RTC-008 =\n%+v\nwant\n%+v", got, want)
	}
	if f, _ := findingByID("F-36"); f.Issue != 1053 || !f.Records("INV-004") {
		t.Errorf("F-36 = %+v, want it filed as issue 1053's and recording INV-004", f)
	}
	gate := Refusal{
		Methods: []string{MethodGate}, Channel: Gate, Code: CodeTooManyRequests, Status: 429,
		RetryAfter: RetryAfterRefill, Prefix: "Too many requests for the discovery documents from this address.",
		Answer: RetryLater, At: refuse(pkgServer, "discoveryRateFailure"),
	}
	if !reflect.DeepEqual(d.Refusals, []Refusal{gate}) {
		t.Errorf("RTC-008 refuses with %+v; want the gate's 429 with the register's Retry-After, charging nothing: %+v", d.Refusals, gate)
	}
}

// discoveryShape is what TestDecisions_DiscoveryDocuments_AreBoundedPerAddressByIssue1053
// holds RTC-008 to, its lists joined so the row compares as one value.
type discoveryShape struct {
	kind                        Kind
	key, stdio                  Key
	class                       Class
	source                      Source
	malformed                   Malformed
	zero                        Zero
	flags, envs, config, values string
	table                       bool
	capacity                    Capacity
	protects                    bool
	partner, findings, decided  string
}

// discoveryShapeOf reads a row into a discoveryShape.
func discoveryShapeOf(d Decision) discoveryShape {
	return discoveryShape{
		kind: d.Kind, key: d.Key, stdio: d.StdioKey, class: d.Class,
		source: d.Source, malformed: d.Malformed, zero: d.Zero,
		flags: strings.Join(d.Flags, ","), envs: strings.Join(d.Envs, ","), config: strings.Join(d.Config, ","),
		values: strings.Join(d.Values, ","),
		table:  d.Table, capacity: d.AtCapacity,
		protects: d.ProtectsProcess, partner: d.Partner,
		findings: strings.Join(d.Findings, ","), decided: strings.Join(d.Decided, ","),
	}
}

// chargesTheAggregate reports whether a charged failure's refusal, the one of
// the same function, status, prefix and challenge, names AUB-006 among the
// budgets it is charged to. An uncharged failure charges nothing.
func chargesTheAggregate(f Failure) bool {
	if !f.Charged {
		return false
	}
	for _, d := range Decisions() {
		for _, r := range d.Refusals {
			same := r.At.Name == f.At.Name && r.Status == f.Status && r.Prefix == f.Prefix && r.Challenge == f.Challenge
			if same && slices.Contains(r.Charged, "AUB-006") {
				return true
			}
		}
	}
	return false
}

// TestDecisions_SessionRefusal_IsOneAnswerByIssue1102 pins what issue 1102
// decided for the gate's refusal of a session ID on --stateless=false: one
// answer, in words true both of a session another credential opened and of one
// this process does not hold, because it idled out, was deleted, went with its
// credential's pool entry, or was opened before a restart or on another
// replica. The words it replaced named the first case only, and so told a
// client whose own session had ended that it had presented somebody else's.
//
// Two answers would need a record of each credential's ended session IDs,
// state keyed on a value the caller mints and so a row and a capacity of its
// own, and would still have to be worded so as not to tell a caller that
// another credential holds the ID, which INV-019 forbids. The one sentence
// needs neither, so the row stays a rule with no value and no table, its one
// refusal is the terminated-session 404 the transport prescribes, and the
// decision is recorded on it. The log tells the two cases apart, which is the
// gate's business and not the register's.
func TestDecisions_SessionRefusal_IsOneAnswerByIssue1102(t *testing.T) {
	d, ok := Lookup("ADM-007")
	if !ok {
		t.Fatal("ADM-007 names no row")
	}
	if !slices.Equal(d.Decided, []string{"issue 1102"}) {
		t.Errorf("ADM-007 records %v, want issue 1102's decision", d.Decided)
	}
	if want := "a session ID that names no session open for the presented credential"; d.Resource != want {
		t.Errorf("ADM-007 is about %q, want %q: the refusal answers another credential's session and an ended one alike", d.Resource, want)
	}
	if d.Kind != Rule || d.Disposition != Ruled || len(d.Values) != 0 || d.Table || d.AtCapacity != CapacityNone {
		t.Errorf("ADM-007 is kind %v, disposition %v, values %v, table %v, capacity %v; want a rule that keeps nothing, "+
			"since telling the cases apart would need a record of ended session IDs", d.Kind, d.Disposition, d.Values, d.Table, d.AtCapacity)
	}
	gate := Refusal{
		Methods: []string{MethodGate}, Channel: Gate, Code: codeInvalidRequest, Status: 404,
		Prefix: "This session is not open for the presented credential.", Answer: StartOver,
		At: refuse(pkgServer, "sessionOwnershipFailure"),
	}
	if !reflect.DeepEqual(d.Refusals, []Refusal{gate}) {
		t.Errorf("ADM-007 refuses with %+v; want the one terminated-session 404, true of both cases: %+v", d.Refusals, gate)
	}
}

// TestDecisions_TwoMCPClauses_AreDecidedByIssue959 pins what issue 959
// decided about the two clauses of MCP the server meets in part: the tool-call
// bucket stays off by default on stdio, and the response profile chosen from
// clientInfo stays as a deliberate deviation. Both are recorded as decisions
// on the rows they concern, which therefore no longer carry F-19 and F-33;
// the findings themselves stay in the register's list, filed as issue 959's,
// because a decision answers a finding rather than removing it from the
// specification. The two defaults the stdio position rests on are pinned with
// every other value, in TestValues_HoldTheirPins.
func TestDecisions_TwoMCPClauses_AreDecidedByIssue959(t *testing.T) {
	for _, tc := range []struct {
		id      string
		finding string
	}{
		{"RTC-001", "F-19"},
		{"IDN-013", "F-33"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, ok := Lookup(tc.id)
			if !ok {
				t.Fatalf("%s names no row", tc.id)
			}
			if !slices.Contains(d.Decided, "issue 959") || d.Carries(tc.finding) {
				t.Errorf("%s: decided %v, carries %s %v; want issue 959's decision recorded and %s no longer carried",
					tc.id, d.Decided, tc.finding, d.Carries(tc.finding), tc.finding)
			}
			if FindingIssue(tc.finding) != 959 {
				t.Errorf("%s is filed as issue %d, want it kept as issue 959's", tc.finding, FindingIssue(tc.finding))
			}
		})
	}
}

// TestDecisions_CodexUserAgentFallback_IsDecidedByIssue1043 pins what issue
// 1043 decided on IDN-013: a request whose session knows no client, which is
// every request at 2025-11-25 or earlier over stateless HTTP, falls back to
// the User-Agent. The decision is recorded beside issue 959's, since it widens
// the deviation that issue accepted rather than replacing it; the key stays
// the session, because over stateless HTTP the session is the POST whose
// header is read; and the function that reads the header is a declared site,
// so the audit holds the row to it.
func TestDecisions_CodexUserAgentFallback_IsDecidedByIssue1043(t *testing.T) {
	d, ok := Lookup("IDN-013")
	if !ok {
		t.Fatal("IDN-013 names no row")
	}
	if !slices.Equal(d.Decided, []string{"issue 959", "issue 1043"}) || d.Key != KeySession {
		t.Errorf("IDN-013: decided %v, key %v; want issue 959 then issue 1043 recorded and the session kept as the key", d.Decided, d.Key)
	}
	if !slices.Contains(d.Sites, enforce(pkgClientCompat, "profileFromUserAgent")) {
		t.Errorf("IDN-013 declares %v, want the User-Agent reader among its sites", d.Sites)
	}
}

// TestDecisions_TierFallback_IsINV008sRecordedException holds issue 952's
// decision on F-09: unknown scopes resolve wide (ADM-003) and an unknown tier
// resolves narrow, to Free with an enterprise build's warning (AUT-003, issue
// 900), and the second is kept as INV-008's recorded exception. Both rows
// record the decision and carry F-09 no longer. AUT-003 carries F-10 no longer
// either: issue 956 answers a call for an action the tier removed as existing
// and needing a higher tier, which an operator can pin when detection was
// wrong (Ask the operator), where it used to call the action unknown. AUT-003
// also records issue 1224, which added the third question the tier is asked on
// GitLab.com, the plans of the top-level groups the caller is a member of,
// with its own page size and page bound, issue 1239, which refuses a param
// the tier pruned from a served action's schema with the tier it needs, and
// issue 1782, which tells a step of the probe GitLab did not answer from one
// it answered, so the Free an unanswered step leaves is provisional rather
// than this exception, and issue 1491, which asks the instance plan first
// from GitLab 19.6, so a free plan there is an answer rather than this
// exception.
func TestDecisions_TierFallback_IsINV008sRecordedException(t *testing.T) {
	for _, tc := range []struct {
		id      string
		decided []string
	}{
		{"ADM-003", []string{"ADR-0018", "issue 952"}},
		{"AUT-003", []string{"issue 900", "issue 952", "issue 1224", "issue 956", "issue 1239", "issue 1782", "issue 1491"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, ok := Lookup(tc.id)
			if !ok {
				t.Fatalf("%s names no row", tc.id)
			}
			if !slices.Equal(d.Decided, tc.decided) || d.Carries("F-09") {
				t.Errorf("%s: decided %v, carries F-09 %v; want %v and F-09 no longer carried", tc.id, d.Decided, d.Carries("F-09"), tc.decided)
			}
		})
	}
	if tier, _ := Lookup("AUT-003"); len(tier.Findings) != 0 {
		t.Errorf("AUT-003 carries %v, want nothing: issue 956 answered F-10", tier.Findings)
	}
	if FindingIssue("F-09") != 952 {
		t.Errorf("F-09 is filed as issue %d, want it kept as issue 952's", FindingIssue("F-09"))
	}
}

// TestDecisions_ToolCallRefusal_AnswersF20UnderIssue961 pins what the work of
// issue 961 answered on RTC-001: the tools/call refusal a middleware makes
// carries the resultType its revision requires (labeled by the middleware up
// to go-sdk v1.8.0 and by go-sdk since v1.9.0), so the row records the issue
// and no longer carries F-20. F-21, which the same issue tracks, is still
// carried, since the issue stays open for it, and F-20 stays in the register's
// list, filed as issue 961's.
func TestDecisions_ToolCallRefusal_AnswersF20UnderIssue961(t *testing.T) {
	d, _ := Lookup("RTC-001")
	if !slices.Contains(d.Decided, "issue 961") || d.Carries("F-20") || !d.Carries("F-21") {
		t.Errorf("RTC-001: decided %v, findings %v; want issue 961 recorded, F-20 no longer carried and F-21 still carried",
			d.Decided, d.Findings)
	}
	if FindingIssue("F-20") != 961 {
		t.Errorf("F-20 is filed as issue %d, want it kept as issue 961's", FindingIssue("F-20"))
	}
}

// TestDecisions_StaleStatements_AreAnsweredByIssue960 pins what issue 960
// corrected in the two rows whose comments it restated. HLD-001's reason is
// quoted from maxListenStreamsPerCredential, names the ceiling by the unit it
// is kept in and uses no share word, so the INV-003 departure F-04 recorded is
// gone, while F-21, the go-sdk behavior issue 961 tracks, is still carried.
// POL-002's comments say that size pressure consults serverpool.WithInUse as
// the idle sweep does, so F-26 is gone. Both rows record the issue, and both
// findings stay filed as issue 960's.
func TestDecisions_StaleStatements_AreAnsweredByIssue960(t *testing.T) {
	for _, tc := range []struct {
		id      string
		dropped string
		kept    []string
	}{
		{"HLD-001", "F-04", []string{"F-21"}},
		{"POL-002", "F-26", nil},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, _ := Lookup(tc.id)
			if !slices.Contains(d.Decided, "issue 960") || d.Carries(tc.dropped) || !slices.Equal(d.Findings, tc.kept) {
				t.Errorf("%s: decided %v, findings %v; want issue 960 recorded, %s no longer carried and %v kept",
					tc.id, d.Decided, d.Findings, tc.dropped, tc.kept)
			}
			if FindingIssue(tc.dropped) != 960 {
				t.Errorf("%s is filed as issue %d, want it kept as issue 960's", tc.dropped, FindingIssue(tc.dropped))
			}
		})
	}

	listen, _ := Lookup("HLD-001")
	if listen.ReasonAt.Name != "maxListenStreamsPerCredential" {
		t.Errorf("HLD-001 quotes its reason from %s, want maxListenStreamsPerCredential, the ceiling's own name", listen.ReasonAt.Name)
	}
	for _, word := range []string{"fair", "quota", "entitlement", "per server"} {
		t.Run(word, func(t *testing.T) {
			if strings.Contains(strings.ToLower(listen.Reason), word) {
				t.Errorf("HLD-001's reason %q says %q, which INV-003 or ADR-0020 no longer allows of a per-credential ceiling", listen.Reason, word)
			}
		})
	}
}

// TestDecisions_PerCredentialAllowances_AreAnsweredByIssue955 pins what issue
// 955 decided for the three allowances whose reasons were about a GitLab user
// while their key is the pool entry: the tool-call bucket (RTC-001), the
// watcher pause on a GitLab 429 (RTC-005) and the watcher cap (HLD-003). Each
// stays on the entry, and its quoted reason now says what the entry bounds,
// one credential's own requests or watchers, in the entry's unit and with no
// per-user, per-token or share word, so each is class R as HLD-001 is and
// none disagrees. The two tenant rows record that no allowance is keyed on the
// tenant (F-01). F-21 stays where it was, since issue 961 answers it, and
// every finding issue 955 answered stays filed as its own; IDN-008 carried
// F-28 beside them until issue 953 answered it, which
// TestDecisions_TheTenantsInstance_IsAnsweredByIssue953 pins.
// TestDecisions_UpstreamRetries_StateTheirCostUnderIssue955 pins the retries.
func TestDecisions_PerCredentialAllowances_AreAnsweredByIssue955(t *testing.T) {
	for _, tc := range []struct {
		id    string
		kept  []string
		entry bool
	}{
		{"RTC-001", []string{"F-21"}, true},
		{"RTC-005", nil, true},
		{"HLD-003", []string{"F-21"}, true},
		{"RTC-006", nil, false},
		{"IDN-002", nil, false},
		{"IDN-008", nil, false},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, _ := Lookup(tc.id)
			if !slices.Contains(d.Decided, "issue 955") || !slices.Equal(d.Findings, tc.kept) {
				t.Errorf("%s: decided %v, findings %v; want issue 955 recorded and %v kept", tc.id, d.Decided, d.Findings, tc.kept)
			}
			if tc.entry {
				assertReasonInEntryUnit(t, d)
			}
		})
	}

	for _, finding := range []string{"F-01", "F-02", "F-05", "F-06", "F-32"} {
		t.Run(finding, func(t *testing.T) {
			for _, d := range Decisions() {
				if d.Carries(finding) {
					t.Errorf("%s still carries %s, which issue 955 answered", d.ID, finding)
				}
			}
			if FindingIssue(finding) != 955 {
				t.Errorf("%s is filed as issue %d, want it kept as issue 955's", finding, FindingIssue(finding))
			}
		})
	}
}

// assertReasonInEntryUnit holds a row whose reason issue 955 restated to class
// R, with the unit it states and the unit of what it bounds both the entry's,
// and to a quoted reason that names neither a GitLab user, nor GitLab's
// per-token limits, nor a share.
func assertReasonInEntryUnit(t *testing.T, d Decision) {
	t.Helper()
	if d.Class != ClassR || d.Disagrees() || d.StatedUnit.Unit() != UnitCredential || d.ReasonUnit.Unit() != UnitCredential {
		t.Errorf("%s: class %d, disagrees %v, stated %s, reason %s; want class R with its reason in the entry's unit",
			d.ID, d.Class, d.Disagrees(), d.StatedUnit, d.ReasonUnit)
	}
	for _, word := range []string{"user", "per-token", "per token", "fair", "quota", "entitlement"} {
		t.Run(word, func(t *testing.T) {
			if strings.Contains(strings.ToLower(d.Reason), word) {
				t.Errorf("%s's reason %q says %q; a number on the entry states what the entry bounds", d.ID, d.Reason, word)
			}
		})
	}
}

// TestDecisions_TheTenantsInstance_IsAnsweredByIssue953 pins what issue 953
// changed in the row that resolves the tenant (IDN-008). An OAuth tool call
// was attributed to the user id alone, because the verifier's admission
// carried no instance and ResolveIdentity read the id and the name from it,
// and the telemetry identity policy recorded the user id alone in every mode
// (F-28). The admission now carries the instance it was verified against and
// the identity the handlers resolve keeps it, so the row records the issue
// and carries the finding no longer, and its sites still name the two places
// the instance rides: the admission and the resolution. F-28 stays filed as
// issue 953's.
func TestDecisions_TheTenantsInstance_IsAnsweredByIssue953(t *testing.T) {
	tenant, _ := Lookup("IDN-008")
	if !slices.Contains(tenant.Decided, "issue 953") || tenant.Carries("F-28") || len(tenant.Findings) != 0 {
		t.Errorf("IDN-008: decided %v, findings %v; want issue 953 recorded and F-28 no longer carried", tenant.Decided, tenant.Findings)
	}
	if FindingIssue("F-28") != 953 {
		t.Errorf("F-28 is filed as issue %d, want it kept as issue 953's", FindingIssue("F-28"))
	}
	for _, site := range []Site{enforce(pkgOAuth, "admitToken"), enforce(pkgToolutil, "ResolveIdentity")} {
		t.Run(site.Name, func(t *testing.T) {
			if !slices.Contains(tenant.Sites, site) {
				t.Errorf("IDN-008's sites %v no longer name %s.%s, where the instance rides", tenant.Sites, site.Pkg, site.Name)
			}
		})
	}
}

// TestDecisions_TheRequestStatesPrincipal_IsAnsweredByIssue953 pins what issue
// 953 changed in the row that bounds signed multi-round-trip request state
// (IDN-011). The state was bound to its call and its expiry and to no
// principal, so on a server the credentials of one configuration shape share,
// state issued under one credential verified under any other for its whole
// life (F-12). Its decision for F3 binds it to the pool entry's owner token,
// which the credential binding puts on the request and the state's MACs cover
// without carrying it, so the row records the issue and carries the finding no
// longer, keeps its lifetime, and names the two places the principal is
// decided: where the binding installs it and where the flow reads it. F-12
// stays filed as issue 953's.
func TestDecisions_TheRequestStatesPrincipal_IsAnsweredByIssue953(t *testing.T) {
	state, _ := Lookup("IDN-011")
	if !slices.Contains(state.Decided, "issue 953") || state.Carries("F-12") || len(state.Findings) != 0 {
		t.Errorf("IDN-011: decided %v, findings %v; want issue 953 recorded and F-12 no longer carried", state.Decided, state.Findings)
	}
	if FindingIssue("F-12") != 953 {
		t.Errorf("F-12 is filed as issue %d, want it kept as issue 953's", FindingIssue("F-12"))
	}
	if !slices.Equal(state.Values, []string{"RequestStateTTL"}) {
		t.Errorf("IDN-011's values = %v, want the lifetime it already had", state.Values)
	}
	for _, site := range []Site{
		alias(pkgElicitation, "stateTTL", "RequestStateTTL"),
		enforce(pkgElicitation, "decodeState"),
		enforce(pkgElicitation, "FlowFromRequest"),
		enforce(pkgServer, "withCredentialState"),
	} {
		t.Run(site.Name, func(t *testing.T) {
			if !slices.Contains(state.Sites, site) {
				t.Errorf("IDN-011's sites %v do not name %s.%s", state.Sites, site.Pkg, site.Name)
			}
		})
	}
}

// TestDecisions_TheUnattributedRequest_IsAnsweredByIssue953 pins what issue
// 953 changed in the row that decides what a request no credential was bound
// to runs under (IDN-007). On a server shared by a configuration shape it used
// to run under the shell's default state, which held a bucket and a listen
// counter of its own, so every such request drew on one budget, and a
// tools/list or a listen asking only for list-changed notifications, which no
// handler refuses, was answered and held there (F-15). The shared shell now
// holds no default state, and a middleware right after the binding refuses
// those two, so the row records the issue and carries the finding no longer,
// names the middleware among its sites, and declares tools/list beside the
// resource and prompt methods on the internal error they share. F-15 stays
// filed as issue 953's.
func TestDecisions_TheUnattributedRequest_IsAnsweredByIssue953(t *testing.T) {
	unbound, _ := Lookup("IDN-007")
	if !slices.Contains(unbound.Decided, "issue 953") || unbound.Carries("F-15") || len(unbound.Findings) != 0 {
		t.Errorf("IDN-007: decided %v, findings %v; want issue 953 recorded and F-15 no longer carried", unbound.Decided, unbound.Findings)
	}
	if FindingIssue("F-15") != 953 {
		t.Errorf("F-15 is filed as issue %d, want it kept as issue 953's", FindingIssue("F-15"))
	}
	for _, site := range []Site{
		enforce(pkgServer, "serverShell.defaultCredentialState"),
		enforce(pkgServer, "serverShell.stateFor"),
		enforce(pkgServer, "refuseUnattributed"),
	} {
		t.Run(site.Name, func(t *testing.T) {
			if !slices.Contains(unbound.Sites, site) {
				t.Errorf("IDN-007's sites %v do not name %s.%s", unbound.Sites, site.Pkg, site.Name)
			}
		})
	}
	refusalOf := func(method string) (Refusal, bool) {
		for _, r := range unbound.Refusals {
			if slices.Contains(r.Methods, method) {
				return r, true
			}
		}
		return Refusal{}, false
	}
	for _, tc := range []struct {
		method string
		at     Site
	}{
		{"tools/list", refuse(pkgToolutil, "UnattributedRequestError")},
		{"subscriptions/listen", refuse(pkgServer, "errUnboundSubscribe")},
	} {
		t.Run(tc.method, func(t *testing.T) {
			r, declared := refusalOf(tc.method)
			if !declared || r.Channel != RPC || r.Code != codeInternalError || r.Answer != RetryLater || r.At != tc.at {
				t.Errorf("IDN-007's refusal of %s = %+v (declared %v); want the internal error held at %s.%s",
					tc.method, r, declared, tc.at.Pkg, tc.at.Name)
			}
		})
	}
}

// TestDecisions_UpstreamRetries_StateTheirCostUnderIssue955 pins what issue
// 955 decided for the upstream retries (RTC-006): they keep their values, and
// the row states what they cost, at most three upstream requests for each
// request a handler sends, which the tool-call bucket's one charge per call
// does not see (F-32).
func TestDecisions_UpstreamRetries_StateTheirCostUnderIssue955(t *testing.T) {
	retries, _ := Lookup("RTC-006")
	if want := []string{"UpstreamRetries", "UpstreamRetryWaitMax", "UpstreamRetryStep"}; !slices.Equal(retries.Values, want) {
		t.Errorf("RTC-006 values = %v, want %v kept", retries.Values, want)
	}
	if !strings.Contains(retries.Fixed, "at most three upstream requests") {
		t.Errorf("RTC-006's fixed reason %q does not state what one request costs upstream", retries.Fixed)
	}
}

// TestDecisions_OAuthVerification_IsBoundedByIssue950 pins what issue 950
// decided for the two things on the OAuth admission path that grew with what
// callers send. The identity cache (ADM-005) has a constant capacity and takes
// an expired or least recently used identity to hold a new one, which crosses
// keys and so records the decision; the verification's round trips (ADM-014)
// run under a ceiling keyed on the process that no operator can change, with
// slots of its own rather than the pool's probe slots (POL-006), and a request
// that waited in vain is told to retry and is charged nothing (its words are
// held by TestDecisions_ADM014_RefusesInADM002sWords). No row carries F-29 or
// F-30 any longer, and both stay filed as issue 950's.
func TestDecisions_OAuthVerification_IsBoundedByIssue950(t *testing.T) {
	cache, _ := Lookup("ADM-005")
	if !slices.Contains(cache.Values, "OAuthCacheCapacity") || cache.AtCapacity != EvictAcrossKeys ||
		!slices.Contains(cache.Decided, "issue 950") {
		t.Errorf("ADM-005: values %v, at capacity %d, decided %v; want OAuthCacheCapacity evicting across keys by issue 950",
			cache.Values, cache.AtCapacity, cache.Decided)
	}

	slots, _ := Lookup("ADM-014")
	if slots.Key != KeyProcess || slots.Source != Constant || !slots.ProtectsProcess || slots.AtCapacity != WaitThenRefuse ||
		!slices.Contains(slots.Decided, "issue 950") {
		t.Errorf("ADM-014: key %s, source %d, protects the process %v, at capacity %d, decided %v; "+
			"want a constant on the process that waits then refuses, by issue 950",
			slots.Key, slots.Source, slots.ProtectsProcess, slots.AtCapacity, slots.Decided)
	}
	for _, r := range slots.Refusals {
		if r.Answer != RetryLater || len(r.Charged) != 0 {
			t.Errorf("ADM-014 refuses with %s charging %v; want retry later, charging nothing", r.Answer, r.Charged)
		}
	}

	probes, _ := Lookup("POL-006")
	for _, value := range slots.Values {
		if slices.Contains(probes.Values, value) {
			t.Errorf("ADM-014 and POL-006 share %s; the verifier's slots are its own", value)
		}
	}

	for _, id := range []string{"ADM-002", "ADM-005", "ADM-014", "POL-006"} {
		t.Run(id, func(t *testing.T) {
			d, _ := Lookup(id)
			if d.Carries("F-29") || d.Carries("F-30") {
				t.Errorf("%s still carries %v", id, d.Findings)
			}
		})
	}
	for _, finding := range []string{"F-29", "F-30"} {
		t.Run(finding, func(t *testing.T) {
			if FindingIssue(finding) != 950 {
				t.Errorf("%s is filed as issue %d, want it kept as issue 950's", finding, FindingIssue(finding))
			}
		})
	}
}

// TestDecisions_ADM014_RefusesInADM002sWords pins the refusal of the
// verification ceiling to the one ADM-002 gives a verification with no verdict,
// field for field: the same function, status, code, text and Retry-After. The
// next action is the same, and a sentence of its own would tell a caller that
// others are verifying; a caller that knows the instance to be healthy can
// still infer that much from being refused at all, which is the one bit
// INV-019 accepts for a bound keyed on the process, and this is what keeps the
// wording from adding to it.
func TestDecisions_ADM014_RefusesInADM002sWords(t *testing.T) {
	slots, _ := Lookup("ADM-014")
	admission, _ := Lookup("ADM-002")
	shared := func(r Refusal) bool {
		return slices.ContainsFunc(admission.Refusals, func(a Refusal) bool {
			return a.At == r.At && a.Status == r.Status && a.Code == r.Code && a.Prefix == r.Prefix && a.RetryAfter == r.RetryAfter
		})
	}
	if len(slots.Refusals) != 1 || !shared(slots.Refusals[0]) {
		t.Errorf("ADM-014 refuses with %+v; want exactly one refusal, ADM-002's for a verification with no verdict, "+
			"so a caller is not told others are verifying", slots.Refusals)
	}
}

// findingsOfNoRow are the findings that record no row's departure, so no row
// has carried them since the register landed: F-24 is a message the SDK gives
// the server no way to send, and F-23 and F-27 are stale statements in
// comments and documents. Each is closed in its issue without a row changing.
var findingsOfNoRow = []string{"F-23", "F-24", "F-27"}

// TestDecisions_AFindingNoRowCarries_IsAnsweredByItsIssue holds the rule the
// package comment states: a finding stops being carried only when its issue
// answers it, and the answer is recorded in the Decided of a row. A finding
// dropped from a row by mistake is carried by nothing and answered by nothing,
// and fails its subtest unless it is one of findingsOfNoRow, which a row must
// then not carry either. The answered set is named as well, because a row
// records the issue that decided and not the finding it answered, so a finding
// whose issue answered another one elsewhere (F-31 while issue 951 had
// answered only F-03 on RTC-007) would pass its subtest if it were dropped;
// the next finding answered joins that list in the change that answers it, as
// F-29 and F-30 did when issue 950 bounded the OAuth identity cache and
// verification, F-31 did when issue 951 bounded the stateful sessions, F-20
// did when the tool-call refusal was given its resultType under issue 961,
// F-17 did when issue 952 stopped misreading a fine-grained token, at the
// read_api narrowing and at both doors, F-09 did when issue 952 recorded
// the tier's Free fallback as INV-008's exception, F-08 did when issue 952
// set the read_api minimum at the legacy door as well as the OAuth one, and
// F-07 and F-10 did when issue 956 gave each refusal the code the standard
// assigns to what it says and answered a tier-removed action with its cause,
// and F-14 and F-25 did when issue 954 keyed the authentication budgets on the
// /64 with a /48 aggregate and a named unix-socket key, and stated the
// distinct-credential budget's reason as GitLab 19.5 answered it, and F-35 did
// when issue 982 bounded the transport-source budget's record of charged pairs
// per source and to the sources its limiter recorded, and F-11 did when issue
// 958 stated the rule for what a row does at capacity, and F-16 and F-34 did
// when issue 958 stated each zero it kept from meaning off, made the zeros a
// flag and its variable read apart mean one thing, stopped a zero failure
// window switching the distinct-credential budget off, and wrote each default
// and fallback once, and F-13 did when issue 957 moved every variable a row
// names onto the configuration package's list, read through it, and gave
// the listen ceiling its flag, and F-04 and F-26 did when issue 960 stated
// the listen ceiling's reason in its own unit with no share word and said
// that size pressure consults serverpool.WithInUse as the idle sweep does,
// and F-01, F-02, F-05, F-06 and F-32 did when issue 955 kept on the entry
// the three allowances whose reasons were about a GitLab user, stated each
// reason in the entry's unit, and stated what the upstream retries cost, and
// F-18 did when issue 955 gave the budget GitLab.com keeps for the
// deployment's address a count on the process, every request sent upstream
// counted where the transports meet and limited by nothing, which no row
// records because it bounds nothing, and F-28 did when issue 953 put the
// instance on the identity of an OAuth tool call and on what telemetry
// records about a caller, and F-12 did when issue 953 bound signed request
// state to the pool entry it was issued under as well as to its call.
func TestDecisions_AFindingNoRowCarries_IsAnsweredByItsIssue(t *testing.T) {
	carried := map[string]bool{}
	decided := map[string]bool{}
	for _, d := range Decisions() {
		for _, f := range d.Findings {
			carried[f] = true
		}
		for _, by := range d.Decided {
			decided[by] = true
		}
	}
	var answered []string
	for _, f := range AllFindings() {
		ofNoRow := slices.Contains(findingsOfNoRow, f.ID)
		if !carried[f.ID] && !ofNoRow {
			answered = append(answered, f.ID)
		}
		t.Run(f.ID, func(t *testing.T) {
			by := "issue " + strconv.Itoa(f.Issue)
			switch {
			case carried[f.ID] && ofNoRow:
				t.Errorf("%s is declared to record no row's departure, yet a row carries it", f.ID)
			case !carried[f.ID] && !ofNoRow && !decided[by]:
				t.Errorf("%s is carried by no row and no row records %s's decision; restore it to the rows it describes, or record the issue that answered it in their Decided", f.ID, by)
			}
		})
	}
	if got, want := strings.Join(answered, ","), "F-01,F-02,F-03,F-04,F-05,F-06,F-07,F-08,F-09,F-10,F-11,F-12,F-13,F-14,F-15,F-16,F-17,F-18,F-19,F-20,F-25,F-26,F-28,F-29,F-30,F-31,F-32,F-33,F-34,F-35"; got != want {
		t.Errorf("findings answered and carried by no row = %s, want %s", got, want)
	}
}

// TestDecisions_ZeroExceptions_AreDecidedByIssue958 pins the zeros issue 958
// states as exceptions rather than switching them off, each recorded through
// ZeroBy in place of F-34: the pool size's zero refused at startup
// (POL-001), the tool-call bucket's burst refused beside a positive rate
// while a zero rate still switches the bucket off (RTC-001), and the
// credential age ceiling and the watcher ceiling, two Go options whose zero
// selects the default (ADM-008, HLD-003), and the OAuth cache TTL's zero
// refused at startup by its flag as by its variable (ADM-005), where the flag
// used to replace it with the default. No row carries F-34 any longer: the
// other three that did had a zero that meant off and was read apart, the
// failure window's, which switched the distinct-credential budget off with it
// (AUB-001, AUB-003), and the session timeout's, whose variable refused what
// its flag reads as off (END-005), and each now records issue 958.
func TestDecisions_ZeroExceptions_AreDecidedByIssue958(t *testing.T) {
	for _, tc := range []struct {
		id       string
		zero     Zero
		settings []SettingZero
	}{
		{"ADM-005", ZeroRefused, nil},
		{"POL-001", ZeroRefused, nil},
		{"RTC-001", ZeroOff, []SettingZero{{Config: "RateLimitBurst", Zero: ZeroRefused}}},
		{"ADM-008", ZeroSelectsDefault, nil},
		{"HLD-003", ZeroSelectsDefault, nil},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, _ := Lookup(tc.id)
			if d.Zero != tc.zero || !slices.Equal(d.SettingZeros, tc.settings) {
				t.Errorf("%s: zero %d, settings %v; want %d and %v", tc.id, d.Zero, d.SettingZeros, tc.zero, tc.settings)
			}
			if d.ZeroBy != "issue 958" || !slices.Contains(d.Decided, "issue 958") || d.Carries("F-34") {
				t.Errorf("%s: zero by %q, decided %v, findings %v; want issue 958 recorded as the decision and no F-34",
					tc.id, d.ZeroBy, d.Decided, d.Findings)
			}
		})
	}
	for _, id := range []string{"AUB-001", "AUB-003", "END-005"} {
		t.Run(id, func(t *testing.T) {
			d, _ := Lookup(id)
			if d.Zero != ZeroOff || d.ZeroBy != "" || d.OffWith != "" || !slices.Contains(d.Decided, "issue 958") {
				t.Errorf("%s: zero %d, zero by %q, off with %q, decided %v; want a zero that switches it off alone, "+
					"and issue 958 recorded", id, d.Zero, d.ZeroBy, d.OffWith, d.Decided)
			}
		})
	}
	for _, d := range Decisions() {
		if d.Carries("F-34") {
			t.Errorf("%s carries F-34, which issue 958 answered", d.ID)
		}
	}
}

// TestDecisions_CapacityRule_AnswersF11UnderIssue958 pins the rows F-11 was
// carried by, the two whose behavior at capacity no rule judged before issue
// 958 stated one: the rejected-token cache evicts its oldest record, which a
// table kept before admission may, and the authentication tables stop
// counting a new key, which their silent refusals say. Each records the
// issue, no row carries F-11 any longer, and F-11 stays in the register's
// list, filed as issue 958's.
func TestDecisions_CapacityRule_AnswersF11UnderIssue958(t *testing.T) {
	for _, tc := range []struct {
		id       string
		capacity Capacity
	}{
		{"ADM-006", EvictOldest},
		{"AUB-004", StopCounting},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, _ := Lookup(tc.id)
			if d.AtCapacity != tc.capacity || !slices.Contains(d.Decided, "issue 958") || d.Carries("F-11") {
				t.Errorf("%s: at capacity %d, decided %v, findings %v; want %d, issue 958 recorded and no F-11",
					tc.id, d.AtCapacity, d.Decided, d.Findings, tc.capacity)
			}
		})
	}
	for _, d := range Decisions() {
		if d.Carries("F-11") {
			t.Errorf("%s carries F-11, which the capacity rule answers", d.ID)
		}
	}
	if FindingIssue("F-11") != 958 {
		t.Errorf("F-11 is filed as issue %d, want it kept as issue 958's", FindingIssue("F-11"))
	}
}

// TestDecisions_UnreasonedBounds_StateTheirReasonUnderIssue958 pins the five
// rows F-16 recorded as bounds no setting reaches with no reason stated, which
// issue 958 answered by stating one: the rejected-token cache, the credential
// age ceiling, the unexplained-401 interval, the probe bound and the upstream
// retries. Each records the issue and carries F-16 no longer. Nor does any
// other row: the four whose default or fallback was written in two places
// record the issue too, the revalidation interval, the pool size and the idle
// timeout, which the pool aliased from the register in place of stating them a
// second time, and the transport-source budget, whose window falls back to the
// default through the one helper and whose 500 states its reason here.
func TestDecisions_UnreasonedBounds_StateTheirReasonUnderIssue958(t *testing.T) {
	for _, id := range []string{"ADM-006", "ADM-008", "ADM-010", "POL-006", "RTC-006"} {
		t.Run(id, func(t *testing.T) {
			d, _ := Lookup(id)
			if d.Fixed == "" || !slices.Contains(d.Decided, "issue 958") || d.Carries("F-16") {
				t.Errorf("%s: fixed %q, decided %v, findings %v; want a reason, issue 958 recorded and no F-16",
					id, d.Fixed, d.Decided, d.Findings)
			}
		})
	}
	if d, _ := Lookup("AUB-002"); d.Fixed == "" {
		t.Error("AUB-002 states no reason its 500 is fixed")
	}
	for _, id := range []string{"ADM-009", "AUB-002", "POL-001", "POL-004"} {
		t.Run(id+" writes its default once", func(t *testing.T) {
			if d, _ := Lookup(id); !slices.Contains(d.Decided, "issue 958") {
				t.Errorf("%s records %v, want issue 958, which wrote its default or fallback once", id, d.Decided)
			}
		})
	}
	for _, d := range Decisions() {
		if d.Carries("F-16") {
			t.Errorf("%s carries F-16, which issue 958 answered", d.ID)
		}
	}
}

// TestDecisions_PoolDefaults_AreAliasesOfTheRegister pins the three defaults
// issue 958 found stated twice, once in internal/config and again as the
// pool's own fallback: the pool size, the revalidation interval and the idle
// timeout. The pool's statements are aliases of the register's constants now,
// declared as such on POL-001, ADM-009 and POL-004, so a change of value is one
// edit and check-tenancy's G2 holds every place that reads it; none of the
// three keeps a Pin, a site holding a literal of its own. The role stays for a
// value that has to be stated twice, which G4 holds to its constant, so this
// asks it of these three rows and not of the register.
func TestDecisions_PoolDefaults_AreAliasesOfTheRegister(t *testing.T) {
	for _, tc := range []struct{ id, name, value string }{
		{"POL-001", "defaultMaxSize", "PoolSize"},
		{"ADM-009", "DefaultRevalidateInterval", "RevalidateInterval"},
		{"POL-004", "DefaultIdleTimeout", "PoolIdleTimeout"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			d, _ := Lookup(tc.id)
			if !slices.Contains(d.Sites, alias(pkgPool, tc.name, tc.value)) {
				t.Errorf("%s declares %v, want serverpool's %s an alias of %s", tc.id, d.Sites, tc.name, tc.value)
			}
			for _, s := range d.Sites {
				if s.Role == Pin {
					t.Errorf("%s declares %s.%s as a Pin, a second statement of %s", tc.id, s.Pkg, s.Name, s.Reads)
				}
			}
		})
	}
}

// TestDecisions_GoOptions_AreTheValuesOnlyTestsSet pins the rows whose value
// only a Go option reaches, which no production code sets and no operator can:
// the pool's credential age option (ADM-008), the watcher manager's Options
// fields, its per-credential ceiling (HLD-003) and its lease, cadence and
// lifetime (HLD-007), and the pool's provisional tier wait (AUT-010). Each says
// why its value is fixed, as a constant does, and no other row is declared a
// Go option's.
func TestDecisions_GoOptions_AreTheValuesOnlyTestsSet(t *testing.T) {
	var options []string
	for _, d := range Decisions() {
		if d.Source != OptionOnly {
			continue
		}
		options = append(options, d.ID)
		if d.Fixed == "" {
			t.Errorf("%s: a Go option's value with no reason it is fixed", d.ID)
		}
	}
	if want := []string{"ADM-008", "AUT-010", "HLD-003", "HLD-007"}; !slices.Equal(options, want) {
		t.Errorf("the rows only a Go option reaches are %v, want %v", options, want)
	}
}

// TestDecisions_MalformedExceptions_AreDecidedByIssue957 pins the
// malformed-value policies issue 957 keeps as exceptions to refusing startup,
// each recorded through MalformedBy with the issue among the row's decisions:
// a value that does not parse is skipped when it is one directory of a stdio
// allow-list (AUT-006), and read as off when it is the opt-out of the
// destination guard, so a typo never turns the guard off (DST-003); the listen
// ceiling warns and keeps its default, as the stdio line limit does, so that a
// typo cannot take a client down with the server (HLD-001, RQB-004); and the
// tool name as a metric dimension falls back to auto (IDN-014). Every other
// row's malformed value refuses startup, or every value of it means something
// (AcceptsAny), or the row has none, which is what the rule's own
// [malformedDeparts] says.
func TestDecisions_MalformedExceptions_AreDecidedByIssue957(t *testing.T) {
	exceptions := []struct {
		id     string
		policy Malformed
	}{
		{"AUT-006", SkipEntry},
		{"DST-003", ReadsAsOff},
		{"HLD-001", WarnKeepDefault},
		{"IDN-014", WarnKeepDefault},
		{"RQB-004", WarnKeepDefault},
	}
	var want []string
	for _, tc := range exceptions {
		want = append(want, tc.id)
		t.Run(tc.id, func(t *testing.T) {
			d, _ := Lookup(tc.id)
			if d.Malformed != tc.policy {
				t.Errorf("%s: malformed policy %d, want %d", tc.id, d.Malformed, tc.policy)
			}
			if d.MalformedBy != "issue 957" || !slices.Contains(d.Decided, "issue 957") {
				t.Errorf("%s: malformed by %q, decided %v; want issue 957 recorded as the decision", tc.id, d.MalformedBy, d.Decided)
			}
		})
	}
	var departing []string
	for _, d := range Decisions() {
		if d.MalformedBy != "" || malformedDeparts(d.Malformed) {
			departing = append(departing, d.ID)
		}
	}
	if !slices.Equal(departing, want) {
		t.Errorf("the rows whose malformed value departs from refusing startup, or that name a decision for one, are %v, want %v", departing, want)
	}
}

// TestDecisions_UploadLimit_RefusesAMalformedValueByIssue1170 pins what issue
// 1170 decided for the upload limit (RQB-007): a value that does not parse,
// one that is not positive and one above the ceiling refuse startup on both
// transports, which is every limit's policy (INV-017). HTTP mode used to warn
// and use the default for the first two and the maximum for the third, and
// the row stated no policy at all, so nothing held it to either answer. The
// refusal is enforced by the one reader both transports call and by the
// overlay HTTP mode reads it through.
func TestDecisions_UploadLimit_RefusesAMalformedValueByIssue1170(t *testing.T) {
	d, ok := Lookup("RQB-007")
	if !ok {
		t.Fatal("RQB-007 names no row")
	}
	if d.Malformed != RefuseStartup || d.MalformedBy != "" || !slices.Equal(d.Decided, []string{"issue 1170"}) {
		t.Errorf("RQB-007: malformed %d by %q, decided %v; want a refused start, the default policy, decided by issue 1170",
			d.Malformed, d.MalformedBy, d.Decided)
	}
	if !slices.Equal(d.Flags, []string{"--upload-max-file-size"}) || !slices.Equal(d.Envs, []string{"GITLAB_MCP_UPLOAD_MAX_FILE_SIZE"}) {
		t.Errorf("RQB-007: flags %v, envs %v; want --upload-max-file-size and the variable it writes", d.Flags, d.Envs)
	}
	var missing []string
	for _, site := range []Site{enforce(pkgConfig, "UploadMaxFileSizeFromEnv"), enforce(pkgConfig, "loadOverlayUploadLimit")} {
		if !slices.Contains(d.Sites, site) {
			missing = append(missing, site.Name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("RQB-007 does not name %v in %s, where a malformed value is refused", missing, pkgConfig)
	}
}

// TestDecisions_ASettingOnARowWithNoValueSource_StatesItsMalformedPolicy pins
// the policy of every row that names a flag or a variable without a value
// source of its own: the request bounds an operator sets and the escape hatch
// of the free instance choice. Four of them stated none, which says no
// operator writes a value, beside the flag or the variable an operator writes
// it in. The flag package refuses a value of a numeric, duration or boolean
// flag it cannot parse, and the action timeout's and the upload limit's
// variables are refused on both transports by the readers the configuration
// package holds to their bounds, so each of the four refuses startup (issue
// 1170). The stdio line limit is the fifth, whose value warns and keeps the
// default by issue 957's decision.
func TestDecisions_ASettingOnARowWithNoValueSource_StatesItsMalformedPolicy(t *testing.T) {
	want := map[string]Malformed{
		"ADM-015": RefuseStartup,
		"DST-002": RefuseStartup,
		"RQB-001": RefuseStartup,
		"RQB-004": WarnKeepDefault,
		"RQB-005": RefuseStartup,
		"RQB-007": RefuseStartup,
	}
	var named []string
	for _, d := range Decisions() {
		if d.Source == SourceNone && (len(d.Flags) > 0 || len(d.Envs) > 0) {
			named = append(named, d.ID)
		}
	}
	slices.Sort(named)
	if ids := slices.Sorted(maps.Keys(want)); !slices.Equal(named, ids) {
		t.Errorf("the rows naming a setting with no value source are %v, want %v", named, ids)
	}
	for _, id := range named {
		t.Run(id, func(t *testing.T) {
			d, _ := Lookup(id)
			if d.Malformed != want[id] {
				t.Errorf("flags %v, envs %v, malformed policy %d; want %d", d.Flags, d.Envs, d.Malformed, want[id])
			}
		})
	}
}

// TestDecisions_LocalAllowLists_AreReadFromStdiosEnvironmentAlone pins the
// value source issue 957 gave AUT-006, the one row on it. RQB-004's stdio
// line is read on stdio alone too, but a per-request bound is declared with
// no value source. AUT-006's three allow-lists are consulted once a
// caller-supplied local path is admitted, and a server reached over HTTP
// refuses every such path first (RQB-008), so INV-017's flag, which it asks
// of a setting in HTTP mode, has nothing to configure. The row names the
// variables and no flag, and exists on stdio.
func TestDecisions_LocalAllowLists_AreReadFromStdiosEnvironmentAlone(t *testing.T) {
	var stdioOnly []string
	for _, d := range Decisions() {
		if d.Source == StdioEnvOnly {
			stdioOnly = append(stdioOnly, d.ID)
		}
	}
	if want := []string{"AUT-006"}; !slices.Equal(stdioOnly, want) {
		t.Errorf("the rows only stdio's environment reaches are %v, want %v", stdioOnly, want)
	}
	d, _ := Lookup("AUT-006")
	wantEnvs := []string{"GITLAB_MCP_ALLOWED_UPLOAD_DIRS", "GITLAB_MCP_ALLOWED_DOWNLOAD_DIRS", "GITLAB_MCP_ALLOWED_IMPORT_DIRS"}
	if !slices.Equal(d.Envs, wantEnvs) || len(d.Flags) != 0 || d.StdioKey != KeyProcess {
		t.Errorf("AUT-006: envs %v, flags %v, stdio key %s; want the three allow-lists, no flag and the process on stdio",
			d.Envs, d.Flags, d.StdioKey)
	}
}

// TestDecisions_TelemetryToolName_IsARowOfItsOwn pins IDN-014, the row issue
// 957 gave GITLAB_MCP_TELEMETRY_TOOL_NAME, which no row named: a process-wide
// rule set by its flag and its variable, read through the configuration
// package since issue 957 moved the read, so it carries no finding, and
// decided by nothing else the register holds.
func TestDecisions_TelemetryToolName_IsARowOfItsOwn(t *testing.T) {
	d, ok := Lookup("IDN-014")
	if !ok {
		t.Fatal("IDN-014 names no row")
	}
	if d.Source != Configurable || !slices.Equal(d.Flags, []string{"--telemetry-tool-name"}) ||
		!slices.Equal(d.Envs, []string{"GITLAB_MCP_TELEMETRY_TOOL_NAME"}) || len(d.Config) != 0 {
		t.Errorf("IDN-014: source %d, flags %v, envs %v, config %v; want the flag and the variable, carried by no internal/config field",
			d.Source, d.Flags, d.Envs, d.Config)
	}
	if len(d.Findings) != 0 || !slices.Equal(d.Decided, []string{"issue 957"}) {
		t.Errorf("IDN-014: findings %v, decided %v; want none, the variable being read through the configuration package, and issue 957", d.Findings, d.Decided)
	}
	if want := []Site{enforce(pkgServer, "dropToolNameFromMetrics")}; !slices.Equal(d.Sites, want) {
		t.Errorf("IDN-014: sites %v, want %v", d.Sites, want)
	}
}

// TestLookup_FindsARowAndRefusesAnUnknownID reads one row back and asks for one
// that does not exist.
func TestLookup_FindsARowAndRefusesAnUnknownID(t *testing.T) {
	d, ok := Lookup("HLD-001")
	if !ok || d.ID != "HLD-001" || d.Partner != "HLD-002" {
		t.Errorf("Lookup(HLD-001) = %+v, %v", d, ok)
	}
	if _, found := Lookup("HLD-999"); found {
		t.Error("Lookup(HLD-999) found a row")
	}
}

// refusalPin is what a row's refusal must say, written as literals.
type refusalPin struct {
	methods   string
	era       Era
	channel   Channel
	code      int
	status    int
	retry     RetryAfter
	challenge bool
	prefix    string
	answer    Answer
	charged   string
}

// rowPin is what a row must say, written as literals from the specification.
type rowPin struct {
	question    Question
	kind        Kind
	class       Class
	disposition Disposition
	key         Key
	stdio       Key
	stated      Key
	reason      Key
	refusals    []refusalPin
}

// head is everything a pin says but its refusals, in a form that compares.
func (p rowPin) head() [8]uint8 {
	return [8]uint8{
		uint8(p.question), uint8(p.kind), uint8(p.class), uint8(p.disposition),
		uint8(p.key), uint8(p.stdio), uint8(p.stated), uint8(p.reason),
	}
}

// The refusals several rows share, as the specification states them.
const (
	pinRejected = "GitLab rejected this token."
	pinBlocked  = "Too many failed authentication attempts from this address."
	pinListen   = "too many open subscriptions/listen streams ("
	pinWatchers = "subscriptions: too many active subscriptions"
	// The process's two ceilings say the server cannot serve the request now,
	// in words of their own, since issue 956 gave them 503's code.
	pinListenFull   = "the server cannot open another subscriptions/listen stream now ("
	pinWatchersFull = "subscriptions: the server cannot watch another resource now"
	pinRate         = "rate limit exceeded for "
	pinDiscovery    = "Too many requests for the discovery documents from this address."
	pinSeveral      = "This deployment serves several GitLab instances"
	pinSubMeths     = "resources/subscribe,subscriptions/listen"
	pinCharged      = "AUB-001,AUB-002,AUB-003,AUB-006"
	pinRetry503     = "GitLab could not verify this token right now"
	pinBusy         = "This server is busy."
	pinGrant        = "GitLab accepted this token and refused it the permission to read its own user."
	pinBelow        = "GitLab accepted this token, which carries neither the read_api nor the api scope"
	pinScope        = "GitLab rejected this token for lacking the scope"
)

// pinBelowMinimum is the 403 both doors give a credential GitLab accepted that
// carries neither read_api nor api (issue 952), the legacy gate's without a
// challenge and in its own words, the bearer guard's with one and in the words
// it gives a token GitLab refused its own user for want of a scope: uncharged,
// since the token is genuine.
func pinBelowMinimum(challenge bool) refusalPin {
	prefix := pinBelow
	if challenge {
		prefix = pinScope
	}
	return refusalPin{
		methods: "http", channel: Gate, code: -40300, status: 403, challenge: challenge,
		prefix: prefix, answer: WidenScope,
	}
}

// pinGrantRefusal is the 403 both doors give a credential GitLab accepted and
// refused the permission to read its own user, the bearer guard's with a
// challenge and the legacy gate's without: uncharged, since the token is
// genuine, and answered by widening what the credential may do.
func pinGrantRefusal(challenge bool) refusalPin {
	return refusalPin{
		methods: "http", channel: Gate, code: -40300, status: 403, challenge: challenge,
		prefix: pinGrant, answer: WidenScope,
	}
}

func pinBlockedAt() []refusalPin {
	blocked := refusalPin{
		methods: "http", channel: Gate, code: -42900, status: 429, retry: RetryAfterLongestBlock,
		prefix: pinBlocked, answer: RetryLater,
	}
	return []refusalPin{blocked, blocked}
}

func pinListenEnd(reason string, answer Answer) refusalPin {
	return refusalPin{methods: "subscriptions/listen", era: EraModern, channel: ListenEnd, prefix: reason, answer: answer}
}

func pinNarrowed(answer Answer) []refusalPin {
	return []refusalPin{
		{methods: "tools/call", channel: Withheld, answer: answer},
		{methods: "tools/list", channel: Absent, answer: answer},
	}
}

// rowPins is every row's frozen declaration: its question (spec: The
// five questions), kind, class (spec: Alignment classes), disposition, key
// and stdio key (spec: Keys), the unit its reason names and the unit of what
// it cites (spec: Alignment classes), and every refusal with its channel and
// answer (spec: Refusal channels).
//
//nolint:maintidx // one table of literals, one entry per requirement; splitting it would scatter the pins it exists to hold in one place.
func rowPins() map[string]rowPin {
	pins := map[string]rowPin{
		"IDN-001": {Identify, Rule, ClassC, Ruled, KeyRequest, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40100, status: 401, challenge: true,
				prefix: "Authentication required: send a GitLab personal access token", answer: Reauthorize, charged: "AUB-001,AUB-002",
			},
			{
				methods: "http", channel: Gate, code: -40100, status: 401, challenge: true,
				prefix: "Authentication required: send an OAuth access token", answer: Reauthorize, charged: "AUB-001,AUB-002",
			},
		}},
		"IDN-002": {Identify, Rule, ClassR, Ruled, KeyEntry, KeyNone, KeyNone, KeyNone, nil},
		"IDN-003": {Identify, Rule, ClassR, Ruled, KeyOwner, KeyNone, KeyNone, KeyNone, nil},
		"IDN-004": {Identify, Rule, ClassA, Ruled, KeyAddress, KeyNone, KeyNone, KeyNone, nil},
		"IDN-005": {Identify, Rule, ClassA, Ruled, KeySource, KeyNone, KeyNone, KeyNone, nil},
		"IDN-006": {Identify, Rule, ClassR, Mechanism, KeyEntry, KeyNone, KeyNone, KeyNone, nil},
		"IDN-007": {Identify, Rule, ClassP, Ruled, KeyUnbound, KeyNone, KeyNone, KeyNone, []refusalPin{
			{methods: "tools/call", channel: ToolError, answer: RetryLater},
			{
				methods: "tools/list,resources/read,prompts/get", channel: RPC, code: -32603,
				prefix: "this request could not be attributed to a credential", answer: RetryLater,
			},
			{
				methods: pinSubMeths, channel: RPC, code: -32603,
				prefix: "this subscription could not be attributed to a credential", answer: RetryLater,
			},
			{methods: "completion/complete", channel: EmptyCompletion, answer: RetryLater},
		}},
		"IDN-008": {Identify, Rule, ClassT, Ruled, KeyTenant, KeyProcess, KeyNone, KeyNone, nil},
		"IDN-010": {Identify, Rule, ClassC, Mechanism, KeySession, KeyNone, KeyNone, KeyNone, nil},
		"ADM-011": {Identify, Rule, ClassQ, Ruled, KeyRequest, KeyNone, KeyNone, KeyNone, []refusalPin{
			{methods: "http", channel: Gate, code: -32600, status: 400, prefix: pinSeveral, answer: FixRequest},
			{methods: "http", channel: Gate, code: -32600, status: 400, answer: FixRequest},
			{methods: "http", channel: Gate, code: -32600, status: 400, prefix: pinSeveral, answer: FixRequest},
			{
				methods: "http", channel: Gate, code: -40300, status: 403,
				prefix: "This deployment does not serve the GitLab instance", answer: AskOperator,
			},
		}},

		"ADM-001": {Admit, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40100, status: 401, challenge: true, prefix: pinRejected,
				answer: Reauthorize, charged: pinCharged,
			},
			{
				methods: "http", channel: Gate, code: -50300, status: 503,
				prefix: "Could not initialize a GitLab session for this token.", answer: RetryLater,
			},
			pinGrantRefusal(false),
			pinBelowMinimum(false),
			{
				methods: "tools/list,tools/call,resources/list,resources/templates/list,resources/read,resources/subscribe," +
					"prompts/list,prompts/get,completion/complete,subscriptions/listen",
				era: EraStdio, channel: RPC, code: -40300,
				prefix: "GitLab accepted the token this server was started with", answer: WidenScope,
			},
		}},
		"ADM-002": {Admit, Rule, ClassC, Valued, KeyVerified, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40100, status: 401, challenge: true, prefix: pinRejected,
				answer: Reauthorize, charged: pinCharged,
			},
			{methods: "http", channel: Gate, code: -40300, status: 403, challenge: true, answer: WidenScope},
			pinBelowMinimum(true),
			{
				methods: "http", channel: Gate, code: -50300, status: 503, retry: RetryAfterUpstreamOrFixed,
				prefix: pinRetry503 + ";", answer: RetryLater,
			},
			{
				methods: "http", channel: Gate, code: -50300, status: 503, retry: RetryAfterFixed,
				prefix: pinRetry503 + ".", answer: RetryLater,
			},
			pinGrantRefusal(true),
		}},
		"ADM-003": {Admit, Rule, ClassC, Ruled, KeyVerified, KeyNone, KeyNone, KeyNone, nil},
		"ADM-004": {Admit, Rule, ClassC, Ruled, KeyApplication, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40100, status: 401, challenge: true,
				prefix: "This token is valid for the GitLab instance", answer: Reauthorize,
			},
			{
				methods: "http", channel: Gate, code: -50300, status: 503, retry: RetryAfterFixed,
				prefix: "This deployment admits only tokens issued to specific OAuth applications", answer: RetryLater,
			},
		}},
		"ADM-005": {Admit, Lifetime, ClassC, Valued, KeyVerified, KeyNone, KeyNone, KeyNone, nil},
		"ADM-006": {Admit, Lifetime, ClassA, Valued, KeyRefused, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40100, status: 401, challenge: true, prefix: pinRejected,
				answer: Reauthorize, charged: pinCharged,
			},
			pinGrantRefusal(false),
			pinGrantRefusal(true),
			pinBelowMinimum(false),
			pinBelowMinimum(true),
		}},
		"ADM-007": {Admit, Rule, ClassC, Ruled, KeySession, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -32600, status: 404,
				prefix: "This session is not open for the presented credential.", answer: StartOver,
			},
		}},
		"ADM-008": {Admit, Lifetime, ClassC, Valued, KeyEntry, KeyNone, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_reset", StartOver),
		}},
		// Keyed on the process on stdio since issue 1171, where the process
		// re-reads its fine-grained token at the same interval.
		"ADM-009": {Admit, Lifetime, ClassC, Valued, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_revoked", Reauthorize),
		}},
		"ADM-010": {Admit, Lifetime, ClassC, Valued, KeyEntry, KeyNone, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_revoked", Reauthorize),
		}},
		"ADM-012": {Admit, Rule, ClassQ, Ruled, KeyRequest, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40300, status: 403, prefix: "Cross-origin request refused:",
				answer: AskOperator,
			},
		}},
		"ADM-013": {Admit, Rule, ClassQ, Ruled, KeyRequest, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "http", channel: Gate, code: -40300, status: 403,
				prefix: "Request refused: the Host header names a host", answer: AskOperator,
			},
		}},
		"ADM-014": {Admit, Ceiling, ClassP, Valued, KeyProcess, KeyNone, KeyNone, KeyProcess, []refusalPin{
			{
				methods: "http", channel: Gate, code: -50300, status: 503, retry: RetryAfterFixed,
				prefix: "GitLab could not verify this token right now.", answer: RetryLater,
			},
		}},
		"AUB-001": {Admit, Budget, ClassA, Valued, KeyAddress, KeyNone, KeyNone, KeyNone, pinBlockedAt()},
		"AUB-002": {Admit, Budget, ClassA, Valued, KeySource, KeyNone, KeyNone, KeyNone, pinBlockedAt()},
		"AUB-003": {Admit, Budget, ClassA, Valued, KeyAddress, KeyNone, KeyNone, KeyNone, pinBlockedAt()},
		"AUB-004": {Admit, Ceiling, ClassP, Valued, KeyProcess, KeyNone, KeyNone, KeyProcess, []refusalPin{
			{methods: "http", channel: Silent, answer: NoAnswer},
			{methods: "http", channel: Silent, answer: NoAnswer},
		}},
		"AUB-005": {Admit, Lifetime, ClassP, Valued, KeyProcess, KeyNone, KeyNone, KeyNone, nil},
		"AUB-006": {Admit, Budget, ClassA, Valued, KeyNetwork, KeyNone, KeyNone, KeyNone, pinBlockedAt()},
		"POL-006": {Admit, Ceiling, ClassP, Valued, KeyProcess, KeyNone, KeyNone, KeyProcess, []refusalPin{
			{
				methods: "http", channel: Gate, code: -50300, status: 503,
				prefix: "Could not initialize a GitLab session for this token.", answer: RetryLater,
			},
		}},
		"POL-009": {Admit, Rule, ClassC, Mechanism, KeyEntry, KeyNone, KeyNone, KeyNone, nil},
		"DST-001": {Admit, Rule, ClassQ, Ruled, KeyRequest, KeyNone, KeyNone, KeyNone, []refusalPin{
			{methods: "http", channel: Gate, code: -32600, status: 400, answer: AskOperator},
		}},
		"DST-002": {Admit, Rule, ClassP, Ruled, KeyDeployment, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "startup", channel: Startup, prefix: "--allow-any-gitlab-url names no instance and --http-addr ",
				answer: AskOperator,
			},
		}},
		"ADM-015": {Admit, Rule, ClassP, Ruled, KeyDeployment, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "startup", channel: Startup,
				prefix: "--allow-plaintext-http=false, or GITLAB_MCP_ALLOW_PLAINTEXT_HTTP=false, refuses a listener " +
					"that serves plain HTTP on an address other machines can reach, and --http-addr ",
				answer: AskOperator,
			},
		}},

		"AUT-001": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, pinNarrowed(WidenScope)},
		"AUT-002": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, pinNarrowed(WidenScope)},
		"AUT-003": {Authorize, Rule, ClassE, Valued, KeyEntry, KeyProcess, KeyNone, KeyNone, append(pinNarrowed(AskOperator),
			refusalPin{methods: "tools/call", channel: ToolError, answer: AskOperator})},
		"AUT-004": {Authorize, Rule, ClassP, Ruled, KeyDeployment, KeyDeployment, KeyNone, KeyNone, pinNarrowed(AskOperator)},
		"AUT-005": {Authorize, Rule, ClassP, Ruled, KeyProcess, KeyProcess, KeyNone, KeyNone, nil},
		"AUT-006": {Authorize, Rule, ClassP, Ruled, KeyProcess, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{methods: "tools/call", channel: ToolError, answer: AskOperator},
		}},
		"AUT-007": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{
				methods: "tools/call", channel: Withheld,
				prefix: "exists but is not available to a fine-grained personal access token", answer: WidenScope,
			},
			{methods: "tools/list", channel: Absent, answer: WidenScope},
		}},
		"AUT-008": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{
				methods: "tools/call", channel: Withheld,
				prefix: "exists but this fine-grained personal access token was not granted", answer: WidenScope,
			},
			{methods: "tools/list", channel: Absent, answer: WidenScope},
		}},
		"AUT-009": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyNone, KeyNone, KeyNone, append(pinNarrowed(Reauthorize),
			// The answer on a deployment whose door refuses every personal
			// access token (ADM-004's pin).
			refusalPin{methods: "tools/call", channel: Withheld, answer: AskOperator},
		)},
		"AUT-010": {Authorize, Lifetime, ClassE, Valued, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_reset", StartOver),
		}},
		"POL-007": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, nil},
		"DST-003": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{
				methods: "tools/call", channel: ToolError, prefix: "this server refused to connect to that address",
				answer: AskOperator,
			},
		}},
		"IDN-012": {Authorize, Rule, ClassC, Ruled, KeyCredential, KeyProcess, KeyNone, KeyNone, nil},
		"IDN-013": {Authorize, Rule, ClassQ, Ruled, KeySession, KeyProcess, KeyNone, KeyNone, nil},
		"HLD-005": {Authorize, Rule, ClassQ, Ruled, KeyRequest, KeyRequest, KeyNone, KeyNone, []refusalPin{
			{
				methods: pinSubMeths, channel: RPC, code: -32602, prefix: "subscriptions: resource is not subscribable",
				answer: FixRequest,
			},
		}},
		"HLD-006": {Authorize, Rule, ClassC, Ruled, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{
				methods: pinSubMeths, channel: RPC, code: -32602, prefix: "subscriptions: resource inaccessible",
				answer: FixRequest,
			},
		}},
		"HLD-008": {Authorize, Rule, ClassQ, Ruled, KeyRequest, KeyNone, KeyNone, KeyNone, []refusalPin{
			{
				methods: "resources/subscribe", era: EraLegacy, channel: RPC, code: -32600,
				prefix: "resources/subscribe cannot be honored in stateless HTTP mode", answer: FixRequest,
			},
		}},
		"HLD-009": {Authorize, Rule, ClassP, Ruled, KeyDeployment, KeyDeployment, KeyNone, KeyNone, nil},

		"RTC-001": {Allow, Rate, ClassR, Valued, KeyEntry, KeyProcess, KeyCredential, KeyEntry, []refusalPin{
			{methods: "tools/call", channel: ToolError, prefix: pinRate, answer: RetryLater},
			{
				methods: "resources/read,resources/subscribe,subscriptions/listen,prompts/get", channel: RPC,
				code: -42900, prefix: pinRate, answer: RetryLater,
			},
		}},
		"RTC-002": {Allow, Rate, ClassU, Valued, KeyEntry, KeyProcess, KeyNone, KeyNone, []refusalPin{
			{methods: "completion/complete", channel: EmptyCompletion, answer: RetryLater},
		}},
		"RTC-003": {Allow, Rate, ClassR, Valued, KeyEntry, KeyProcess, KeyProcess, KeyProcess, []refusalPin{
			{methods: "tools/list", channel: RPC, code: -42900, prefix: pinRate, answer: RetryLater},
		}},
		"RTC-004": {Allow, Rule, ClassP, Promoted, KeyRequest, KeyRequest, KeyNone, KeyNone, nil},
		"RTC-005": {Allow, Rate, ClassR, Valued, KeyEntry, KeyProcess, KeyCredential, KeyEntry, []refusalPin{
			{methods: pinSubMeths, channel: RPC, code: -42900, prefix: "subscriptions: rate limited", answer: RetryLater},
			{methods: "notifications/resources/updated", channel: Silent, answer: NoAnswer},
		}},
		"RTC-006": {Allow, Bound, ClassQ, Valued, KeyRequest, KeyRequest, KeyNone, KeyNone, nil},
		"RTC-007": {Allow, Rate, ClassP, Valued, KeyProcess, KeyProcess, KeyProcess, KeyProcess, []refusalPin{
			{methods: "tools/list", channel: RPC, code: -42900, prefix: pinRate, answer: RetryLater},
		}},
		"RTC-008": {Allow, Rate, ClassA, Valued, KeyAddress, KeyNone, KeyProcess, KeyProcess, []refusalPin{
			{
				methods: "http", channel: Gate, code: -42900, status: 429, retry: RetryAfterRefill,
				prefix: pinDiscovery, answer: RetryLater,
			},
		}},
		"HLD-001": {Allow, Ceiling, ClassR, Valued, KeyEntry, KeyProcess, KeyEntry, KeyEntry, []refusalPin{
			{methods: "subscriptions/listen", era: EraModern, channel: RPC, code: -42900, prefix: pinListen, answer: RetryLater},
		}},
		"HLD-002": {Allow, Ceiling, ClassP, Valued, KeyProcess, KeyProcess, KeyProcess, KeyProcess, []refusalPin{
			{methods: "subscriptions/listen", era: EraModern, channel: RPC, code: -50300, prefix: pinListenFull, answer: RetryLater},
		}},
		"HLD-003": {Allow, Ceiling, ClassR, Valued, KeyEntry, KeyProcess, KeyCredential, KeyEntry, []refusalPin{
			{methods: pinSubMeths, channel: RPC, code: -42900, prefix: pinWatchers, answer: RetryLater},
			pinListenEnd("watcher_evicted", StartOver),
		}},
		"HLD-004": {Allow, Ceiling, ClassP, Valued, KeyProcess, KeyProcess, KeyProcess, KeyProcess, []refusalPin{
			{methods: pinSubMeths, channel: RPC, code: -50300, prefix: pinWatchersFull, answer: RetryLater},
		}},
		"HLD-007": {Allow, Lifetime, ClassQ, Valued, KeyRequest, KeyRequest, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("lifetime_reached", StartOver),
		}},
		"HLD-010": {Allow, Ceiling, ClassP, Valued, KeyProcess, KeyNone, KeyProcess, KeyProcess, []refusalPin{
			{
				methods: "http", era: EraLegacy, channel: Gate, code: -50300, status: 503, retry: RetryAfterFixed,
				prefix: pinBusy, answer: RetryLater,
			},
		}},
		"HLD-011": {Allow, Ceiling, ClassP, Valued, KeyProcess, KeyNone, KeyProcess, KeyProcess, []refusalPin{
			{
				methods: "http", channel: Gate, code: -50300, status: 503, retry: RetryAfterFixed,
				prefix: pinBusy, answer: RetryLater,
			},
			{methods: "tools/call", channel: ToolError, prefix: pinBusy, answer: RetryLater},
			{
				methods: "resources/read,resources/subscribe,prompts/get", channel: RPC, code: -50300,
				prefix: pinBusy, answer: RetryLater,
			},
			{methods: "completion/complete", channel: EmptyCompletion, answer: RetryLater},
		}},
		"POL-001": {Allow, Ceiling, ClassP, Valued, KeyProcess, KeyNone, KeyNone, KeyNone, nil},
		"POL-002": {Allow, Rule, ClassR, Ruled, KeyEntry, KeyNone, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_evicted", StartOver),
			{methods: "eviction", era: EraLegacy, channel: SessionClose, answer: StartOver},
		}},
		"POL-003": {Allow, Rule, ClassR, Promoted, KeyEntry, KeyNone, KeyNone, KeyNone, nil},
		"POL-004": {Allow, Lifetime, ClassR, Valued, KeyEntry, KeyNone, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_reset", StartOver),
		}},
		"POL-005": {Allow, Rule, ClassR, Mechanism, KeyEntry, KeyNone, KeyNone, KeyNone, nil},
		"IDN-009": {Allow, Rule, ClassP, Ruled, KeyProcess, KeyProcess, KeyNone, KeyNone, nil},
		"IDN-011": {Allow, Lifetime, ClassQ, Valued, KeyRequest, KeyRequest, KeyNone, KeyNone, nil},
		"IDN-014": {Allow, Rule, ClassP, Ruled, KeyProcess, KeyProcess, KeyNone, KeyNone, nil},

		"END-001": {End, Rule, ClassR, Ruled, KeyOwner, KeyNone, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("credential_evicted", StartOver),
			pinListenEnd("credential_reset", StartOver),
			pinListenEnd("credential_revoked", Reauthorize),
			pinListenEnd("shutdown", RetryLater),
		}},
		"END-002": {End, Rule, ClassR, Ruled, KeyOwner, KeyProcess, KeyNone, KeyNone, []refusalPin{
			pinListenEnd("resource_gone", FixRequest),
			pinListenEnd("lifetime_reached", StartOver),
			pinListenEnd("watcher_evicted", StartOver),
		}},
		"END-003": {End, Rule, ClassR, Ruled, KeyOwner, KeyNone, KeyNone, KeyNone, []refusalPin{
			{methods: "eviction", era: EraLegacy, channel: SessionClose, answer: StartOver},
		}},
		"END-004": {End, Rule, ClassR, Mechanism, KeyOwner, KeyNone, KeyNone, KeyNone, nil},
		"END-005": {End, Lifetime, ClassQ, Valued, KeySession, KeyNone, KeyNone, KeyNone, []refusalPin{
			{methods: "expiry", era: EraLegacy, channel: SessionClose, answer: StartOver},
		}},
		"POL-008": {End, Rule, ClassR, Mechanism, KeyOwner, KeyNone, KeyNone, KeyNone, nil},
	}
	for _, id := range []string{
		"RQB-001", "RQB-002", "RQB-003", "RQB-004", "RQB-005", "RQB-006", "RQB-007",
		"RQB-008", "RQB-009", "RQB-010", "RQB-011", "RQB-012", "RQB-013", "RQB-014",
		"RQB-015", "RQB-016",
	} {
		pins[id] = rowPin{Allow, Bound, ClassP, RequestBound, KeyRequest, KeyRequest, KeyNone, KeyNone, nil}
	}
	// A request body only exists over HTTP.
	rqb001 := pins["RQB-001"]
	rqb001.stdio = KeyNone
	pins["RQB-001"] = rqb001
	return pins
}

// TestDecisions_EachRowIsWhatTheSpecificationSays pins every row's answer to
// the literal values the specification states, one subtest per row, so that a
// change to any of them fails one named row. It pins the decision; the layers'
// own tests keep pinning the enforcement.
func TestDecisions_EachRowIsWhatTheSpecificationSays(t *testing.T) {
	pins := rowPins()
	if len(pins) != len(specRequirementIDs) {
		t.Fatalf("%d pins for %d requirements", len(pins), len(specRequirementIDs))
	}
	for _, id := range specRequirementIDs {
		t.Run(id, func(t *testing.T) {
			d, ok := Lookup(id)
			if !ok {
				t.Fatalf("%s has no row", id)
			}
			want := pins[id]
			got := rowPin{d.Question, d.Kind, d.Class, d.Disposition, d.Key, d.StdioKey, d.StatedUnit, d.ReasonUnit, nil}
			if got.head() != want.head() {
				t.Errorf("question, kind, class, disposition, key, stdio key, stated unit, reason unit:\ngot  %v\nwant %v",
					got.head(), want.head())
			}
			if len(d.Refusals) != len(want.refusals) {
				t.Fatalf("%d refusals, want %d", len(d.Refusals), len(want.refusals))
			}
			for i, r := range d.Refusals {
				gotRefusal := refusalPin{
					strings.Join(r.Methods, ","), r.Era, r.Channel, r.Code, r.Status, r.RetryAfter, r.Challenge,
					r.Prefix, r.Answer, strings.Join(r.Charged, ","),
				}
				if gotRefusal != want.refusals[i] {
					t.Errorf("refusal %d:\ngot  %+v\nwant %+v", i, gotRefusal, want.refusals[i])
				}
			}
		})
	}
}

// TestDecisions_EveryRefusalNamesWhereItsTextLives holds every refusal to a
// site with the refuse role, so the gate has somewhere to find its text.
func TestDecisions_EveryRefusalNamesWhereItsTextLives(t *testing.T) {
	for _, d := range Decisions() {
		for i, r := range d.Refusals {
			if r.At.Role != Refuse || r.At.Pkg == "" || r.At.Name == "" {
				t.Errorf("%s refusal %d: At = %+v", d.ID, i, r.At)
			}
			if r.Via != (Site{}) && r.Via.Role != Refuse {
				t.Errorf("%s refusal %d: Via = %+v", d.ID, i, r.Via)
			}
		}
	}
}

// TestDecisions_EverySiteIsNamed holds every site of every row to a package, a
// symbol and a role, and each alias, argument and pin to the constant it
// carries.
func TestDecisions_EverySiteIsNamed(t *testing.T) {
	for _, d := range Decisions() {
		for _, s := range append(append([]Site{}, d.Sites...), d.ReasonAt) {
			if s == (Site{}) {
				continue
			}
			if s.Pkg == "" || s.Name == "" || s.Role == 0 {
				t.Errorf("%s: site %+v", d.ID, s)
			}
			if (s.Role == Alias || s.Role == Arg || s.Role == Pin) && s.Reads == "" {
				t.Errorf("%s: %s %s carries no register constant", d.ID, s.Pkg, s.Name)
			}
		}
		if (d.Reason == "") != (d.ReasonAt == Site{}) {
			t.Errorf("%s: a reason and where it lives go together", d.ID)
		}
	}
}
