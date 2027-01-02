// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// protected_ref_check_test.go covers the comparison of a protected branch or
// tag with the call that wrote it, and the checks made before the write.
package toolutil

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
)

// The entries of the comparison's cases. Each names one ID that stands for
// itself, so a finding says which entry it is about.
var (
	askUser       = ProtectedRefEntry{UserID: new(int64(5))}
	askGroup      = ProtectedRefEntry{GroupID: new(int64(6))}
	askDeployKey  = ProtectedRefEntry{DeployKeyID: new(int64(7))}
	askCustomRole = ProtectedRefEntry{MemberRoleID: new(int64(8))}
	askMaintainer = ProtectedRefEntry{AccessLevel: new(40)}
	askNoOne      = ProtectedRefEntry{AccessLevel: new(0)}

	rowMaintainer = ProtectedRefRow{ID: 1, AccessLevel: 40, Description: "Maintainers"}
	rowDeveloper  = ProtectedRefRow{ID: 2, AccessLevel: 30, Description: "Developers + Maintainers"}
	rowNoOne      = ProtectedRefRow{ID: 3, AccessLevel: 0, Description: "No one"}
	rowUser       = ProtectedRefRow{ID: 4, UserID: 5, AccessLevel: 40, Description: "Ada"}
	rowGroup      = ProtectedRefRow{ID: 5, GroupID: 6, AccessLevel: 40, Description: "Team"}
	rowDeployKey  = ProtectedRefRow{ID: 6, DeployKeyID: 7, AccessLevel: 40, Description: "Maintainers"}
	rowCustomRole = ProtectedRefRow{ID: 7, MemberRoleID: 8, Description: "Releaser"}
	rowHidGroup   = ProtectedRefRow{ID: 8, AccessLevel: 40, Description: "Group"}
	rowHidKey     = ProtectedRefRow{ID: 9, AccessLevel: 40, Description: "Deploy key"}
	rowUnknown    = ProtectedRefRow{ID: 10, AccessLevel: 40, Description: "Something new"}
)

// atID returns entry as an update that names the entry it changes.
func atID(id int64, entry ProtectedRefEntry) ProtectedRefEntry {
	entry.ID = &id
	return entry
}

// removed returns the entry of an update that removes the one id names.
func removed(id int64) ProtectedRefEntry { return ProtectedRefEntry{ID: &id, Destroy: true} }

// TestCompareProtectedRef_AList_FindsWhatIsNotThereAndNothingElse holds the
// comparison of one list to its three outcomes: there, missing and not
// confirmed. A case that expects neither of the last two expects no report.
func TestCompareProtectedRef_AList_FindsWhatIsNotThereAndNothingElse(t *testing.T) {
	entries := func(e ...ProtectedRefEntry) []ProtectedRefEntry { return e }
	rows := func(r ...ProtectedRefRow) []ProtectedRefRow { return r }
	tests := []struct {
		name        string
		level       *int
		entries     []ProtectedRefEntry
		rows        []ProtectedRefRow
		missing     []string
		unconfirmed []string
		// emptyLimitsNobody is the list of who may unprotect.
		emptyLimitsNobody bool
	}{
		{name: "nothing was asked", rows: rows(rowMaintainer)},
		{name: "an entry that names nothing", entries: entries(ProtectedRefEntry{}), rows: rows(rowMaintainer)},
		{
			name:  "every kind is there, in another order",
			level: new(30), entries: entries(askMaintainer, askUser, askGroup, askDeployKey, askCustomRole),
			rows: rows(rowCustomRole, rowDeployKey, rowGroup, rowUser, rowMaintainer, rowDeveloper),
		},
		{name: "a level and an entry of the same role are both answered by one", level: new(40), entries: entries(askMaintainer), rows: rows(rowMaintainer)},
		{name: "a user asked for twice is answered by one", entries: entries(askUser, askUser), rows: rows(rowUser)},
		{
			name:    "every kind is dropped for the default role",
			entries: entries(askUser, askGroup, askDeployKey, askCustomRole), rows: rows(rowMaintainer),
			missing: []string{"list user 5", "list group 6", "list deploy key 7", "list custom role 8"},
		},
		{name: "a level is dropped", level: new(0), rows: rows(rowMaintainer), missing: []string{"level No access"}},
		{name: "no one is let by a list with no entry", level: new(0)},
		{name: "no one asked for by an entry is let by a list with no entry", entries: entries(askNoOne)},
		{name: "a list with no entry limits nobody where Maintainers are the default", level: new(0), emptyLimitsNobody: true, missing: []string{"level No access"}},
		{name: "no one but the deploy key asked for", level: new(0), entries: entries(askDeployKey), rows: rows(rowDeployKey)},
		{name: "no one is dropped beside a role nobody asked for", level: new(0), entries: entries(askDeployKey), rows: rows(rowDeployKey, rowMaintainer), missing: []string{"level No access"}},
		{name: "a role is not held by a list with no entry", level: new(40), missing: []string{"level Maintainer"}},
		{name: "no one beside another role is there", entries: entries(askNoOne, askMaintainer), rows: rows(rowNoOne, rowMaintainer)},
		{name: "a deploy key at the level of a role is not the role", entries: entries(askMaintainer), rows: rows(rowDeployKey), missing: []string{"list Maintainer"}},
		{name: "a role has no description", entries: entries(askMaintainer), rows: rows(ProtectedRefRow{AccessLevel: 40})},
		{name: "a hidden group may be the group", entries: entries(askGroup), rows: rows(rowHidGroup), unconfirmed: []string{"list group 6"}},
		{
			name:    "a hidden group is one of two groups",
			entries: entries(askGroup, ProtectedRefEntry{GroupID: new(int64(66))}), rows: rows(rowHidGroup),
			missing: []string{"list group 66"}, unconfirmed: []string{"list group 6"},
		},
		{
			name:    "a group the rule shows leaves the hidden one to another",
			entries: entries(askGroup, ProtectedRefEntry{GroupID: new(int64(66))}), rows: rows(rowHidGroup, rowGroup),
			unconfirmed: []string{"list group 66"},
		},
		{name: "a deploy key dropped is named once", entries: entries(askDeployKey, askDeployKey, askDeployKey), rows: rows(rowMaintainer), missing: []string{"list deploy key 7"}},
		{name: "a hidden group asked for twice is one that may be there", entries: entries(askGroup, askGroup), rows: rows(rowHidGroup), unconfirmed: []string{"list group 6"}},
		{
			name:    "a group asked for twice is named once beside two hidden ones",
			entries: entries(askGroup, askGroup), rows: rows(rowHidGroup, ProtectedRefRow{ID: 11, AccessLevel: 40, Description: "Group"}),
			unconfirmed: []string{"list group 6"},
		},
		{
			name:    "a hidden group asked for twice leaves the other hidden one to another group",
			entries: entries(askGroup, askGroup, ProtectedRefEntry{GroupID: new(int64(66))}), rows: rows(rowHidGroup, ProtectedRefRow{ID: 11, AccessLevel: 40, Description: "Group"}),
			unconfirmed: []string{"list group 6", "list group 66"},
		},
		{
			name:    "a hidden group asked for twice does not cover another group",
			entries: entries(askGroup, askGroup, ProtectedRefEntry{GroupID: new(int64(66))}), rows: rows(rowHidGroup),
			missing: []string{"list group 66"}, unconfirmed: []string{"list group 6"},
		},
		{name: "a role dropped is named once", entries: entries(askMaintainer, askMaintainer), rows: rows(rowDeveloper), missing: []string{"list Maintainer"}},
		{name: "a hidden group is not a deploy key", entries: entries(askDeployKey), rows: rows(rowHidGroup), missing: []string{"list deploy key 7"}},
		{name: "a group the rule shows is not another group", entries: entries(askGroup), rows: rows(ProtectedRefRow{GroupID: 66, AccessLevel: 40, Description: "Other team"}), missing: []string{"list group 6"}},
		{name: "a hidden key may be the key", entries: entries(askDeployKey), rows: rows(rowHidKey), unconfirmed: []string{"list deploy key 7"}},
		{name: "a hidden key is not a group", entries: entries(askGroup), rows: rows(rowHidKey), missing: []string{"list group 6"}},
		{name: "a user is never hidden", entries: entries(askUser), rows: rows(rowHidGroup, rowUnknown), missing: []string{"list user 5"}},
		{name: "a custom role may be an entry nobody knows", entries: entries(askCustomRole), rows: rows(rowUnknown), unconfirmed: []string{"list custom role 8"}},
		{name: "a hidden entry is not a role", entries: entries(askMaintainer), rows: rows(rowHidGroup, rowHidKey), missing: []string{"list Maintainer"}},
		{name: "a role may be an entry nobody knows", entries: entries(askMaintainer), rows: rows(rowUnknown), unconfirmed: []string{"list Maintainer"}},
		{
			name:    "a role asked for twice is named once beside two entries nobody knows",
			entries: entries(askMaintainer, askMaintainer), rows: rows(rowUnknown, ProtectedRefRow{ID: 11, AccessLevel: 40, Description: "Something newer"}),
			unconfirmed: []string{"list Maintainer"},
		},
		{name: "two IDs of one entry", entries: entries(ProtectedRefEntry{UserID: new(int64(5)), GroupID: new(int64(6))}), rows: rows(rowUser), missing: []string{"list user 5 and group 6"}},
		{name: "an entry is removed by its id", entries: entries(removed(1)), rows: rows(rowDeveloper)},
		{name: "an entry is still there", entries: entries(removed(1)), rows: rows(rowMaintainer), missing: []string{"list entry 1 removed (it is still there)"}},
		{name: "an entry is changed by its id", entries: entries(atID(2, ProtectedRefEntry{AccessLevel: new(30)})), rows: rows(rowMaintainer, rowDeveloper)},
		{name: "an entry keeps its role", entries: entries(atID(1, ProtectedRefEntry{AccessLevel: new(30)})), rows: rows(rowMaintainer, rowDeveloper), missing: []string{"list entry 1 as Developer"}},
		{name: "an entry the rule does not have", entries: entries(atID(9, askMaintainer)), rows: rows(rowMaintainer), missing: []string{"list entry 9"}},
		{name: "an entry is given to a user", entries: entries(atID(4, askUser)), rows: rows(rowUser)},
		{name: "an entry is not given to a user", entries: entries(atID(1, askUser)), rows: rows(rowMaintainer), missing: []string{"list entry 1 as user 5"}},
		{name: "an entry may be given to a hidden group", entries: entries(atID(8, askGroup)), rows: rows(rowHidGroup), unconfirmed: []string{"list entry 8 as group 6"}},
		{name: "an entry named by its id alone", entries: entries(atID(1, ProtectedRefEntry{})), rows: rows(rowMaintainer)},
		{
			name: "an entry answers for its id and no other", entries: entries(askMaintainer, atID(1, askMaintainer), askNoOne), rows: rows(rowNoOne, rowMaintainer),
			missing: []string{"list Maintainer"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := CompareProtectedRef(ProtectedRefUpdated, []ProtectedRefAccess{
				{Param: "list", LevelParam: "level", Level: tc.level, Entries: tc.entries, Rows: tc.rows, EmptyLimitsNobody: tc.emptyLimitsNobody},
			})
			if tc.missing == nil && tc.unconfirmed == nil {
				if report != nil {
					t.Fatalf("report = %+v, want none", report)
				}
				return
			}
			if report == nil {
				t.Fatal("no report, want one")
			}
			if !slices.Equal(report.Missing, tc.missing) || !slices.Equal(report.Unconfirmed, tc.unconfirmed) {
				t.Errorf("missing %q and unconfirmed %q, want %q and %q", report.Missing, report.Unconfirmed, tc.missing, tc.unconfirmed)
			}
			if report.Contradicted() != (len(tc.missing) > 0) {
				t.Errorf("Contradicted() = %t with %q missing", report.Contradicted(), report.Missing)
			}
			if len(report.Extra) != 0 {
				t.Errorf("extra = %q, want none for a rule the call wrote", report.Extra)
			}
		})
	}
}

// TestCompareProtectedRef_ARuleThatWasThere_SaysWhatElseItHolds verifies that a
// rule the call did not write always has a report, and that it names the other
// entries of the lists the call named and of no other list.
func TestCompareProtectedRef_ARuleThatWasThere_SaysWhatElseItHolds(t *testing.T) {
	report := CompareProtectedRef(ProtectedRefExisting, []ProtectedRefAccess{
		{Param: "allowed_to_push", LevelParam: "push_access_level", Level: new(40), Rows: []ProtectedRefRow{rowUser, rowMaintainer, rowCustomRole, rowHidGroup, rowNoOne}},
		{Param: "allowed_to_merge", LevelParam: "merge_access_level", Rows: []ProtectedRefRow{rowDeveloper}},
		{Param: "allowed_to_create", LevelParam: "create_access_level", Entries: []ProtectedRefEntry{askDeployKey}, Rows: []ProtectedRefRow{rowDeployKey, rowDeveloper}},
	})
	if report == nil || report.Contradicted() || len(report.Unconfirmed) != 0 {
		t.Fatalf("report = %+v, want one with nothing missing", report)
	}
	want := []string{"allowed_to_push user 5", "allowed_to_push custom role 8", "allowed_to_push Group", "allowed_to_push No access", "allowed_to_create Developer"}
	if !slices.Equal(report.Extra, want) {
		t.Errorf("extra = %q, want %q", report.Extra, want)
	}
	if ids := report.ExtraIDs("allowed_to_push"); !slices.Equal(ids, []int64{4, 7, 8, 3}) {
		t.Errorf("the ids of the other push entries are %v, want those of the four", ids)
	}
	if ids := report.ExtraIDs("allowed_to_merge"); len(ids) != 0 {
		t.Errorf("a list the call named nothing in has the ids %v, want none", ids)
	}
}

// TestCompareProtectedRef_AGranteeThatIsThere_LeavesTheHiddenOneInTheRule
// verifies that a group the rule shows does not take the entry of one GitLab
// hides as well, which would leave that one out of what else the rule holds.
func TestCompareProtectedRef_AGranteeThatIsThere_LeavesTheHiddenOneInTheRule(t *testing.T) {
	report := CompareProtectedRef(ProtectedRefExisting, []ProtectedRefAccess{
		{Param: "allowed_to_push", Entries: []ProtectedRefEntry{askGroup}, Rows: []ProtectedRefRow{rowGroup, rowHidGroup}},
	})
	if want := []string{"allowed_to_push Group"}; !slices.Equal(report.Extra, want) {
		t.Errorf("extra = %q, want %q", report.Extra, want)
	}
}

// TestCompareProtectedRef_AValue_IsHeldToTheAnswer verifies the flags and the
// name of a rule, and that a report knows the params it found missing.
func TestCompareProtectedRef_AValue_IsHeldToTheAnswer(t *testing.T) {
	if flag := ProtectedRefFlag("allow_force_push", nil, true); flag != nil {
		t.Errorf("a flag the call left out is compared: %+v", flag)
	}
	if report := CompareProtectedRef(ProtectedRefCreated, nil, ProtectedRefFlag("allow_force_push", new(true), true)...); report != nil {
		t.Errorf("report = %+v for a flag that was stored, want none", report)
	}
	report := CompareProtectedRef(ProtectedRefCreated, nil, ProtectedRefFlag("allow_force_push", new(false), true)...)
	if want := []string{"allow_force_push false (GitLab answers true)"}; report == nil || !slices.Equal(report.Missing, want) {
		t.Fatalf("report = %+v, want %q missing", report, want)
	}
	if !report.Missed("name", "allow_force_push") || report.Missed("name") {
		t.Errorf("Missed does not tell the params apart: %q", report.missed)
	}
	var none *ProtectedRefReport
	if none.Missed("name") || none.Contradicted() {
		t.Error("a write with no report is said to miss a part")
	}
}

// TestProtectedRefCard_EachOutcome_SaysWhatHappened verifies the card, the
// error mark and the next steps of each outcome.
func TestProtectedRefCard_EachOutcome_SaysWhatHappened(t *testing.T) {
	var parts []string
	for i := range 13 {
		parts = append(parts, fmt.Sprintf("part %d", i+1))
	}
	tests := []struct {
		name    string
		report  *ProtectedRefReport
		isError bool
		says    []string
		omits   []string
		hints   []string
	}{
		{name: "nothing to say", omits: []string{"Not there", "Not confirmed", "Already protected"}, hints: []string{"usual"}},
		{
			name: "a new rule misses a part", report: &ProtectedRefReport{Write: ProtectedRefCreated, Missing: []string{"one", "two"}, Reason: "because", NextStep: "next"},
			isError: true, says: []string{"The rule was created without a part", "do not repeat this call", "one, two", "because"}, omits: []string{"Not confirmed"}, hints: []string{"next"},
		},
		{
			name: "an updated rule misses a part", report: &ProtectedRefReport{Write: ProtectedRefUpdated, Missing: []string{"one"}, NextStep: "next"},
			isError: true, says: []string{"without applying a part of it"}, hints: []string{"next"},
		},
		{
			name: "a rule that was there misses a part", report: &ProtectedRefReport{Write: ProtectedRefExisting, Missing: []string{"one"}, Extra: []string{"three"}, NextStep: "next"},
			isError: true, says: []string{"nothing was changed", "does not hold all that was asked", "three"}, omits: []string{"This is the rule that was there"}, hints: []string{"next"},
		},
		{
			name: "a rule that was there holds it all", report: &ProtectedRefReport{Write: ProtectedRefExisting},
			says: []string{"nothing was changed. This is the rule that was there"}, omits: []string{"Not there", "not confirmed"}, hints: []string{"usual"},
		},
		{
			name: "a part is not confirmed", report: &ProtectedRefReport{Write: ProtectedRefCreated, Unconfirmed: []string{"one"}},
			says: []string{"Not confirmed", "one", "whose ID GitLab does not show"}, omits: []string{"Not there", "The rule was created"}, hints: []string{"confirm", "usual"},
		},
		{
			name: "ten parts are all named", report: &ProtectedRefReport{Write: ProtectedRefCreated, Missing: parts[:10], NextStep: "next"},
			isError: true, says: []string{"part 9, part 10\n"}, omits: []string{" more"}, hints: []string{"next"},
		},
		{
			name: "the parts past the tenth are counted", report: &ProtectedRefReport{Write: ProtectedRefCreated, Missing: parts, Unconfirmed: parts[:11], NextStep: "next"},
			isError: true, says: []string{"**Not there**: part 1, ", "part 10 and 3 more\n", "part 10 and 1 more\n"}, omits: []string{"part 11"}, hints: []string{"next"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			ProtectedRefCard(&b, "Protected Branch: main", tc.report).End()
			card := b.String()
			for _, want := range tc.says {
				if !strings.Contains(card, want) {
					t.Errorf("the card does not say %q:\n%s", want, card)
				}
			}
			for _, bad := range tc.omits {
				if strings.Contains(card, bad) {
					t.Errorf("the card says %q:\n%s", bad, card)
				}
			}
			if result := ProtectedRefResult(card, tc.report); result.IsError != tc.isError {
				t.Errorf("IsError = %t, want %t", result.IsError, tc.isError)
			}
			if hints := tc.report.Hints("confirm", "usual"); !slices.Equal(hints, tc.hints) {
				t.Errorf("next steps = %q, want %q", hints, tc.hints)
			}
		})
	}
}

// TestProtectedRefLevelInstead_NamesTheRoleAndWhoIsLetIn verifies that the way
// out of an entry list names the param that takes a role, and says who may act
// when a rule names nobody.
func TestProtectedRefLevelInstead_NamesTheRoleAndWhoIsLetIn(t *testing.T) {
	got := ProtectedRefLevelInstead("merge", "merge_access_level")
	for _, want := range []string{"may merge with merge_access_level", "0 for nobody", "names nobody lets Maintainers merge"} {
		t.Run(want, func(t *testing.T) {
			if !strings.Contains(got, want) {
				t.Errorf("text = %q, want it to hold %q", got, want)
			}
		})
	}
}

// TestCheckProtectedRefEntries_ARemovalNeedsItsID verifies that a removal
// GitLab would ignore is refused by the list it is in.
func TestCheckProtectedRefEntries_ARemovalNeedsItsID(t *testing.T) {
	push := ProtectedRefAccess{Param: "allowed_to_push", Entries: []ProtectedRefEntry{askUser, removed(4)}}
	if err := CheckProtectedRefEntries("op", push); err != nil {
		t.Errorf("a removal with its id is refused: %v", err)
	}
	merge := ProtectedRefAccess{Param: "allowed_to_merge", Entries: []ProtectedRefEntry{{UserID: new(int64(5)), Destroy: true}}}
	err := CheckProtectedRefEntries("op", push, merge)
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") || !strings.Contains(err.Error(), "allowed_to_merge") {
		t.Errorf("error = %v, want one that names allowed_to_merge and says nothing was sent", err)
	}
}

// TestNewProtectedRefEntryHint_TheTwoFieldsOfAStoredEntry verifies that the
// two fields a new rule's entry does not have are explained, with the action
// that takes them, and no other field is.
func TestNewProtectedRefEntryHint_TheTwoFieldsOfAStoredEntry(t *testing.T) {
	for field, explained := range map[string]bool{"id": true, "_destroy": true, "deploy_key_id": false, "": false} {
		t.Run(field, func(t *testing.T) {
			hint := NewProtectedRefEntryHint(field, "branch.update_protected")
			if got := strings.Contains(hint, "a new rule has none") && strings.HasSuffix(hint, "branch.update_protected"); got != explained || (hint != "") != explained {
				t.Errorf("hint = %q, explained = %t, want %t", hint, got, explained)
			}
		})
	}
}

// TestProtectedRefNotFoundHint_AnEntryIDIsTheOtherReason verifies that the 404
// of an update is told as a missing rule, and as a missing entry too when the
// call named one by its id: creating the rule would answer 409 then.
func TestProtectedRefNotFoundHint_AnEntryIDIsTheOtherReason(t *testing.T) {
	list := func(entries ...ProtectedRefEntry) ProtectedRefAccess {
		return ProtectedRefAccess{Param: "allowed_to_push", Entries: entries}
	}
	tests := []struct {
		name  string
		lists []ProtectedRefAccess
		entry bool
	}{
		{"no list", nil, false},
		{"entries without an id", []ProtectedRefAccess{list(askUser), list(askGroup)}, false},
		{"an entry with an id in the second list", []ProtectedRefAccess{list(askUser), list(askGroup, removed(4))}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hint := ProtectedRefNotFoundHint("get", "protect", tc.lists...)
			if got := strings.Contains(hint, "no entry with an id") && strings.Contains(hint, "Read the rule with get"); got != tc.entry {
				t.Errorf("the entry is named as a reason = %t, want %t: %s", got, tc.entry, hint)
			}
			if !strings.Contains(hint, "no rule of that name") || !strings.HasSuffix(hint, "with protect") {
				t.Errorf("hint = %q, want it to name the missing rule and the action that creates one", hint)
			}
		})
	}
}

// TestIsProtectedRefEntryTaken_OnlyAnEntry verifies the refusal of an entry the
// rule has is told from the refusals worded like it.
func TestIsProtectedRefEntryTaken_OnlyAnEntry(t *testing.T) {
	tests := []struct {
		name    string
		status  int
		message string
		want    bool
	}{
		{"a push role", http.StatusUnprocessableEntity, "Push access levels access level has already been taken", true},
		{"a merge user", http.StatusUnprocessableEntity, "Merge access levels user has already been taken", true},
		{"a name", http.StatusUnprocessableEntity, "Name has already been taken", false},
		{"another refusal of an entry", http.StatusUnprocessableEntity, "Push access levels user is not a member of the project", false},
		{"another status", http.StatusBadRequest, "Push access levels access level has already been taken", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := &gl.ErrorResponse{Response: &http.Response{StatusCode: tc.status}, Message: tc.message}
			if got := IsProtectedRefEntryTaken(err); got != tc.want {
				t.Errorf("IsProtectedRefEntryTaken(%q) = %t, want %t", tc.message, got, tc.want)
			}
		})
	}
	if hint := ProtectedRefEntryTakenHint("branch.get_protected"); !strings.Contains(hint, "branch.get_protected") || !strings.Contains(hint, "nothing was changed") {
		t.Errorf("hint = %q, want one that says nothing was changed and names the read", hint)
	}
}

// TestCheckCommunityReadsEntries_AReleaseNobodyRead_IsLetThrough verifies that
// a Community Edition instance known by its missing license route alone, whose
// version was not answered, is not judged by a release: the entries are sent,
// and nothing more is asked.
func TestCheckCommunityReadsEntries_AReleaseNobodyRead_IsLetThrough(t *testing.T) {
	gitlab := &testutil.VersionedGitLab{
		VersionStatus: http.StatusInternalServerError, VersionBody: `{"message":"500 Internal Server Error"}`,
		Next: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			testutil.RespondJSON(w, http.StatusNotFound, `{"error":"404 Not Found"}`)
		}),
	}
	client := testutil.NewTestClient(t, gitlab)
	if build := client.ResolveBuild(t.Context()); build != edition.BuildCommunity {
		t.Fatalf("the build is %v, want Community Edition", build)
	}
	asked, sent := gitlab.Asked(), gitlab.Sent()
	list := ProtectedRefAccess{Param: "allowed_to_push", Entries: []ProtectedRefEntry{askDeployKey}}
	if err := CheckCommunityReadsEntries(t.Context(), client, "op", list); err != nil {
		t.Errorf("the entries are refused on a release nobody read: %v", err)
	}
	if gitlab.Asked() != asked || gitlab.Sent() != sent {
		t.Errorf("the check asked GitLab: %d version read(s) and %d other request(s), want %d and %d", gitlab.Asked(), gitlab.Sent(), asked, sent)
	}
}

// TestCommunityEntryIDs_ByBuildAndRelease verifies that an entry named by its
// id is refused only on a Community Edition instance known to run a release
// that drops the id, with the way out the action gave, and that nothing is
// asked of GitLab for it.
func TestCommunityEntryIDs_ByBuildAndRelease(t *testing.T) {
	const (
		wayOut  = "Use the other action"
		refusal = "op: nothing was sent: GitLab Community Edition reads the id and _destroy of an entry of allowed_to_push from 19.7, an older one drops both, and this instance reports 19.6.2. " + wayOut
	)
	named := []ProtectedRefEntry{askDeployKey, {ID: new(int64(7)), Destroy: true}}
	tests := []struct {
		name    string
		version string
		entries []ProtectedRefEntry
		drops   bool
		refused bool
	}{
		{"an older Community Edition", `{"version":"19.6.2","enterprise":false}`, named, true, true},
		{"no entry with an id", `{"version":"19.6.2","enterprise":false}`, []ProtectedRefEntry{askDeployKey}, true, false},
		{"the first release that reads one", `{"version":"19.7.0","enterprise":false}`, named, false, false},
		{"an older Enterprise Edition", `{"version":"19.6.2-ee","enterprise":true}`, named, false, false},
		{"a build and version nobody read", "", named, false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := &testutil.VersionedGitLab{VersionStatus: http.StatusOK, VersionBody: tc.version, Next: http.NotFoundHandler()}
			client := testutil.NewTestClient(t, gitlab)
			if tc.version != "" {
				if _, ok := client.ReadVersion(t.Context()); !ok {
					t.Fatal("the version could not be read")
				}
			}
			asked := gitlab.Asked()
			if got := CommunityDropsEntryIDs(t.Context(), client); got != tc.drops {
				t.Errorf("CommunityDropsEntryIDs() = %t, want %t", got, tc.drops)
			}
			err := CheckCommunityReadsEntryIDs(t.Context(), client, "op", wayOut, ProtectedRefAccess{Param: "allowed_to_push", Entries: tc.entries})
			if (err != nil) != tc.refused {
				t.Errorf("error = %v, want one: %t", err, tc.refused)
			}
			if err != nil && err.Error() != refusal {
				t.Errorf("error = %v, want %q", err, refusal)
			}
			if gitlab.Asked() != asked || gitlab.Sent() != 0 {
				t.Errorf("the check asked GitLab: %d version read(s) and %d other request(s)", gitlab.Asked(), gitlab.Sent())
			}
		})
	}
}

// TestCheckCommunityReadsEntries_ByBuildAndRelease verifies that entries are
// refused only on a Community Edition instance known to run a release that
// drops them.
func TestCheckCommunityReadsEntries_ByBuildAndRelease(t *testing.T) {
	entries := []ProtectedRefEntry{askDeployKey}
	tests := []struct {
		name    string
		version string
		unread  bool
		list    ProtectedRefAccess
		says    string
	}{
		{
			name: "an older Community Edition", version: `{"version":"18.10.8","enterprise":false}`,
			list: ProtectedRefAccess{Param: "allowed_to_push", LevelParam: "push_access_level", Entries: entries}, says: "Leave it out and name a role with push_access_level",
		},
		{
			name: "a list with no level param", version: `{"version":"18.10.8","enterprise":false}`,
			list: ProtectedRefAccess{Param: "allowed_to_create", Entries: entries}, says: "reports 18.10.8. Leave it out",
		},
		{name: "no entries", version: `{"version":"18.10.8","enterprise":false}`, list: ProtectedRefAccess{Param: "allowed_to_push"}},
		{name: "the first release that reads them", version: `{"version":"18.11.0","enterprise":false}`, list: ProtectedRefAccess{Param: "allowed_to_push", Entries: entries}},
		{name: "an older Enterprise Edition", version: `{"version":"18.10.8-ee","enterprise":true}`, list: ProtectedRefAccess{Param: "allowed_to_push", Entries: entries}},
		{name: "a build and version nobody read", unread: true, list: ProtectedRefAccess{Param: "allowed_to_push", Entries: entries}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gitlab := &testutil.VersionedGitLab{VersionStatus: http.StatusOK, VersionBody: tc.version, Next: http.NotFoundHandler()}
			client := testutil.NewTestClient(t, gitlab)
			var asked int64
			if !tc.unread {
				if _, ok := client.ReadVersion(t.Context()); !ok {
					t.Fatal("the version could not be read")
				}
				asked = 1
			}
			err := CheckCommunityReadsEntries(t.Context(), client, "op", tc.list)
			if (err != nil) != (tc.says != "") {
				t.Fatalf("error = %v, want one: %t", err, tc.says != "")
			}
			if err != nil && (!strings.Contains(err.Error(), tc.says) || !strings.Contains(err.Error(), "nothing was sent")) {
				t.Errorf("error = %v, want it to say %q and that nothing was sent", err, tc.says)
			}
			if gitlab.Asked() != asked || gitlab.Sent() != 0 {
				t.Errorf("the check asked GitLab: %d version read(s) and %d other request(s)", gitlab.Asked(), gitlab.Sent())
			}
		})
	}
}
