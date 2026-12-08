// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package paths

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/audit_1to1/internal/structs"
	"github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/apilive"
)

// approvalEntity names the entity the approvals fixture renders, so a
// declaration can be keyed on it and a verdict can be read back with it.
const approvalEntity = "API::Entities::MergeRequestApprovals"

// stubEntityJudgeInputs answers the two reads [EntityJudge] makes of the tree
// with a record built from operations and the published types given.
func stubEntityJudgeInputs(t *testing.T, operations map[string]response, published []publishedType) {
	t.Helper()
	previousRecord, previousPublished := readRecord, readPublished
	readRecord = func(string) (apilive.Document, error) { return fixtureDocument(operations), nil }
	readPublished = func(string) []publishedType { return published }
	t.Cleanup(func() { readRecord, readPublished = previousRecord, previousPublished })
}

// TestEntityJudge_AFieldTheStructsScopeReports_IsJudgedAgainstTheRoutesEntity
// verifies the judge issue 1881 hands the structs scope, end to end through
// the type grain. The approvals GET renders four keys and an approver object
// of two; ConfigOutput publishes approved and approved_by, a declaration
// answers user_can_approve, and nothing answers user_has_approved, while the
// approver type under approved_by leaves approved_at out. client-go's struct
// declares more than the entity sends, approvals_before_merge among them.
func TestEntityJudge_AFieldTheStructsScopeReports_IsJudgedAgainstTheRoutesEntity(t *testing.T) {
	stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
	declaredUnsurfaced = []sentDeclaration{{
		Package: "internal/tools/mrapprovals", Type: "ConfigOutput", Entity: approvalEntity, Field: "user_can_approve",
		Category: categoryReadForItsOwnUse, Reason: "the planted declaration",
	}}
	stubEntityJudgeInputs(t, map[string]response{
		"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": {
			Entity:   approvalEntity,
			Response: []string{"approved", "approved_by", "user_can_approve", "user_has_approved"},
			Nested:   map[string][]string{"approved_by": {"approved_at", "user"}},
		},
	}, []publishedType{{
		Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"},
		Nested: map[string]nestedType{"approved_by": {Name: "ApproverOutput", Fields: []string{"user"}}},
	}})

	judge, err := EntityJudge("")
	if err != nil {
		t.Fatalf("EntityJudge() error = %v", err)
	}

	cases := []struct {
		name    string
		mcpType string
		tag     string
		verdict structs.EntityVerdict
		// entity is checked when set; a nested object's entity is named by
		// the fixture, so the case asks only that one is named.
		entity   string
		category string
	}{
		{name: "a field client-go declares and the entity does not send", mcpType: "ConfigOutput", tag: "approvals_before_merge", verdict: structs.EntityNotSent},
		{name: "a field the type publishes where the record reads it", mcpType: "ConfigOutput", tag: "approved", verdict: structs.EntityPublished},
		{
			name: "a field a declaration answers", mcpType: "ConfigOutput", tag: "user_can_approve",
			verdict: structs.EntityDeclared, entity: approvalEntity, category: categoryReadForItsOwnUse,
		},
		{name: "a field the entity sends and nothing answers", mcpType: "ConfigOutput", tag: "user_has_approved", verdict: structs.EntitySent, entity: approvalEntity},
		{name: "a nested field the object sends and nothing answers", mcpType: "ApproverOutput", tag: "approved_at", verdict: structs.EntitySent},
		{name: "a nested field the object does not send", mcpType: "ApproverOutput", tag: "avatar_url", verdict: structs.EntityNotSent},
		{name: "a type the type grain never held", mcpType: "StateOutput", tag: "approved", verdict: structs.EntityUnjudged},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := judge("mrapprovals", testCase.mcpType, testCase.tag)

			if got.Verdict != testCase.verdict {
				t.Fatalf("verdict = %+v, want %q", got, testCase.verdict)
			}
			if testCase.entity != "" && got.Entity != testCase.entity {
				t.Errorf("entity = %q, want %q", got.Entity, testCase.entity)
			}
			if testCase.verdict == structs.EntitySent && got.Entity == "" {
				t.Error("a gap names no entity, so a reader cannot tell what sends it")
			}
			if got.Category != testCase.category {
				t.Errorf("category = %q, want %q", got.Category, testCase.category)
			}
		})
	}
}

// TestEntityJudge_AnInputItCannotRead_Fails verifies the two ways the judge
// cannot be built are errors, never a judge that calls every field unjudged
// and so hides that nothing was asked.
func TestEntityJudge_AnInputItCannotRead_Fails(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T)
		want    string
	}{
		{
			name: "the live record",
			arrange: func(t *testing.T) {
				t.Helper()
				stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
				stubEntityJudgeInputs(t, approvalOperations, nil)
				readRecord = func(string) (apilive.Document, error) { return apilive.Document{}, errors.New("no such file") }
			},
			want: "read GitLab's live API record: no such file",
		},
		{
			name: "the tool packages",
			arrange: func(t *testing.T) {
				t.Helper()
				stubTypeGrainInputs(t, structs.Pairings{}, errors.New("load failed"), nil)
				stubEntityJudgeInputs(t, approvalOperations, nil)
			},
			want: errTypeGrainDidNotRun.Error(),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			testCase.arrange(t)

			judge, err := EntityJudge("")

			if judge != nil || err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("EntityJudge() = (%v, %v), want no judge and an error naming %q", judge != nil, err, testCase.want)
			}
		})
	}
}

// TestEntityJudge_ATypeSkippedAtTheTopAndHeldNested_IsNotJudgedFromTheNestedSite
// verifies the judge never reads a type only from where another type nests it
// when the type grain met it at the top and held it against nothing. Here
// ApproverOutput is also a top-level type with no pairing: the approver
// object under approved_by does not send avatar_url, which would have taken
// the field off the list although nothing asked what ApproverOutput's own
// routes send, while approved_at, which the nested object does send, stays a
// gap.
func TestEntityJudge_ATypeSkippedAtTheTopAndHeldNested_IsNotJudgedFromTheNestedSite(t *testing.T) {
	stubTypeGrainInputs(t, approvalPairing, nil, approvalRoutes)
	declaredUnsurfaced = nil
	stubEntityJudgeInputs(t, map[string]response{
		"GET /api/v4/projects/{id}/merge_requests/{merge_request_iid}/approvals": {
			Entity:   approvalEntity,
			Response: []string{"approved", "approved_by"},
			Nested:   map[string][]string{"approved_by": {"approved_at", "user"}},
		},
	}, []publishedType{
		{
			Package: "internal/tools/mrapprovals", Name: "ConfigOutput", Fields: []string{"approved", "approved_by"},
			Nested: map[string]nestedType{"approved_by": {Name: "ApproverOutput", Fields: []string{"user"}}},
		},
		{Package: "internal/tools/mrapprovals", Name: "ApproverOutput", Fields: []string{"user"}},
	})

	judge, err := EntityJudge("")
	if err != nil {
		t.Fatalf("EntityJudge() error = %v", err)
	}

	cases := []struct {
		name    string
		tag     string
		verdict structs.EntityVerdict
	}{
		{name: "a field the nested object does not send", tag: "avatar_url", verdict: structs.EntityUnjudged},
		{name: "a field the nested object sends and nothing answers", tag: "approved_at", verdict: structs.EntitySent},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := judge("mrapprovals", "ApproverOutput", testCase.tag); got.Verdict != testCase.verdict {
				t.Errorf("verdict = %+v, want %q", got, testCase.verdict)
			}
		})
	}
}

// TestEntityIndex_Judge_TheWorstSiteDecides verifies how one type held at
// several sites is judged: a site that sends the field with nothing answering
// its absence makes it a gap whatever the others say, and below that a
// declaration outranks a publication, which outranks a site that does not
// send it. A type the type grain skipped at the top is unjudged unless a site
// makes the field a gap.
func TestEntityIndex_Judge_TheWorstSiteDecides(t *testing.T) {
	sends := func(published bool) typeSite {
		return typeSite{Package: "internal/tools/widgets", Type: "Output", Sent: map[string]bool{"color": true}, Published: map[string]bool{"color": published}}
	}
	silent := typeSite{Package: "internal/tools/widgets", Type: "Output", Sent: map[string]bool{"id": true}}
	nested := typeSite{Package: "internal/tools/widgets", Type: "Output", Under: "parent", Sent: map[string]bool{"color": true}}
	declared := UnsurfacedField{Package: "internal/tools/widgets", Type: "Output", Under: "parent", Field: "color", Entity: "API::Entities::Parent", Category: categoryReadForItsOwnUse}
	gap := UnsurfacedField{Package: "internal/tools/widgets", Type: "Output", Field: "color", Entity: "API::Entities::Widget"}
	skippedTop := typeSite{Package: "internal/tools/widgets", Type: "Output", Skipped: true}

	cases := []struct {
		name     string
		sites    typeSites
		findings []UnsurfacedField
		want     structs.EntityJudgment
	}{
		{name: "no site sends the field", sites: typeSites{silent}, want: structs.EntityJudgment{Verdict: structs.EntityNotSent}},
		{name: "a publication outranks a site that does not send it", sites: typeSites{silent, sends(true)}, want: structs.EntityJudgment{Verdict: structs.EntityPublished}},
		{
			name: "a declaration outranks a publication", sites: typeSites{sends(true), nested}, findings: []UnsurfacedField{declared},
			want: structs.EntityJudgment{Verdict: structs.EntityDeclared, Entity: "API::Entities::Parent", Category: categoryReadForItsOwnUse},
		},
		{
			name: "a gap at one site outranks every answer at the others", sites: typeSites{nested, sends(true), sends(false)}, findings: []UnsurfacedField{declared, gap},
			want: structs.EntityJudgment{Verdict: structs.EntitySent, Entity: "API::Entities::Widget"},
		},
		{name: "a type skipped at the top is not judged by a nested site that does not send it", sites: typeSites{skippedTop, silent}, want: structs.EntityJudgment{Verdict: structs.EntityUnjudged}},
		{
			name: "a type skipped at the top is not judged by a nested site that answers it", sites: typeSites{nested, skippedTop, sends(true)}, findings: []UnsurfacedField{declared},
			want: structs.EntityJudgment{Verdict: structs.EntityUnjudged},
		},
		{
			name: "a gap at a nested site outranks a skip at the top", sites: typeSites{skippedTop, sends(false)}, findings: []UnsurfacedField{gap},
			want: structs.EntityJudgment{Verdict: structs.EntitySent, Entity: "API::Entities::Widget"},
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			got := newEntityIndex(testCase.sites, testCase.findings).judge("widgets", "Output", "color")

			if !reflect.DeepEqual(got, testCase.want) {
				t.Errorf("judge() = %+v, want %+v", got, testCase.want)
			}
		})
	}
}

// TestTypeSite_StructsKey_NamesTheTypeWhereItIsDeclared verifies the join to
// the structs scope's names: a shared shape a domain package nests is declared
// in toolutil, and the structs scope reports it there, so a site under
// releases holding toolutil.CommitOutput answers for toolutil's CommitOutput.
func TestTypeSite_StructsKey_NamesTheTypeWhereItIsDeclared(t *testing.T) {
	cases := []struct {
		name string
		site typeSite
		want [2]string
	}{
		{name: "a domain type", site: typeSite{Package: "internal/tools/mrapprovals", Type: "ConfigOutput"}, want: [2]string{"mrapprovals", "ConfigOutput"}},
		{name: "a shared shape", site: typeSite{Package: "internal/tools/releases", Type: "toolutil.CommitOutput"}, want: [2]string{"toolutil", "CommitOutput"}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := testCase.site.structsKey(); got != testCase.want {
				t.Errorf("structsKey() = %v, want %v", got, testCase.want)
			}
		})
	}
}
