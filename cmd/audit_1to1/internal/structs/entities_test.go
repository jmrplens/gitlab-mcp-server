// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package structs

import (
	"reflect"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/cmdutil"
)

// TestDiffOutputGroup_AFieldTheTypeLeavesOut_IsHeldToTheEntityItsRoutesRender
// verifies the question issue 1881 moved this scope to: a field client-go
// declares and the output type does not publish is a finding only when the
// entity the type's routes render sends it and nothing accounts for its
// absence, or when nothing judged the type at all. Each case plants the
// judge's answer for the one field the type leaves out, which is what the
// paths scope's type grain would say about it: a smaller entity that does not
// send it, a field client-go models that no route sends, a field read from the
// captured response and published, a declared absence, a real gap, and a type
// the record could not judge.
func TestDiffOutputGroup_AFieldTheTypeLeavesOut_IsHeldToTheEntityItsRoutesRender(t *testing.T) {
	cases := []struct {
		name         string
		judgment     EntityJudgment
		wantReported bool
		wantUnjudged bool
		wantEntity   string
	}{
		{name: "the smaller entity of a nested reference", judgment: EntityJudgment{Verdict: EntityNotSent}},
		{name: "a field only client-go declares", judgment: EntityJudgment{Verdict: EntityNotSent}},
		{name: "a field read from the captured response", judgment: EntityJudgment{Verdict: EntityPublished}},
		{
			name:     "a field a declaration answers",
			judgment: EntityJudgment{Verdict: EntityDeclared, Entity: "API::Entities::Widget", Category: "sdk-route-no-handler-calls"},
		},
		{
			name:         "a field the entity sends and the type does not publish",
			judgment:     EntityJudgment{Verdict: EntitySent, Entity: "API::Entities::Widget"},
			wantReported: true, wantEntity: "API::Entities::Widget",
		},
		{name: "a type the record could not judge", judgment: EntityJudgment{Verdict: EntityUnjudged}, wantReported: true, wantUnjudged: true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var asked [][3]string
			run := newDiffRun()
			run.entities = func(pkg, mcpType, tag string) EntityJudgment {
				asked = append(asked, [3]string{pkg, mcpType, tag})
				return testCase.judgment
			}

			g := run.diffOutputGroup("fixturepkg", widgetGroup())

			if want := [][3]string{{"fixturepkg", "WidgetOutput", "color"}}; !reflect.DeepEqual(asked, want) {
				t.Errorf("judge asked about %v, want only the field the type leaves out: %v", asked, want)
			}
			var want []missingField
			if testCase.wantReported {
				want = []missingField{{Tag: "color", SDKType: "string", Entity: testCase.wantEntity, Unjudged: testCase.wantUnjudged}}
			}
			if !reflect.DeepEqual(g.MissingFields, want) {
				t.Errorf("missing fields = %+v, want %+v", g.MissingFields, want)
			}
			var answers []entityAnswer
			if !testCase.wantReported {
				answers = []entityAnswer{{
					Package: "fixturepkg", MCPType: "WidgetOutput", SDKType: "v2.Widget", Tag: "color",
					Verdict: testCase.judgment.Verdict, Entity: testCase.judgment.Entity, Category: testCase.judgment.Category,
				}}
			}
			if !reflect.DeepEqual(run.entityAnswers, answers) {
				t.Errorf("answered = %+v, want %+v", run.entityAnswers, answers)
			}
		})
	}
}

// TestDiffOutputGroup_WithoutAJudge_ReportsEveryMissingField verifies that a
// run nothing judges keeps the old list: every field the type leaves out is a
// finding, and none is marked unjudged, which would say a record was asked.
func TestDiffOutputGroup_WithoutAJudge_ReportsEveryMissingField(t *testing.T) {
	run := newDiffRun()

	g := run.diffOutputGroup("fixturepkg", widgetGroup())

	want := []missingField{{Tag: "color", SDKType: "string"}}
	if !reflect.DeepEqual(g.MissingFields, want) {
		t.Errorf("missing fields = %+v, want %+v", g.MissingFields, want)
	}
	if len(run.entityAnswers) != 0 {
		t.Errorf("answered = %+v, want none without a judge", run.entityAnswers)
	}
}

// TestCountAnswers_EachVerdict_IsCountedApart verifies the three figures the
// summary gives the fields the record answered, which a reader weighs the
// shorter list by, and that a field no record judged is counted in none of
// them, since nothing answered it.
func TestCountAnswers_EachVerdict_IsCountedApart(t *testing.T) {
	answers := []entityAnswer{
		{Verdict: EntityNotSent},
		{Verdict: EntityNotSent},
		{Verdict: EntityNotSent},
		{Verdict: EntityPublished},
		{Verdict: EntityDeclared},
		{Verdict: EntityDeclared},
		{Verdict: EntityUnjudged},
	}
	var summary reportSummary

	countAnswers(&summary, answers)

	got := [3]int{summary.MissingOutputNotSent, summary.MissingOutputPublished, summary.MissingOutputDeclared}
	if got != [3]int{3, 1, 2} {
		t.Errorf("counted %v (not sent, published, declared), want [3 1 2]", got)
	}
}

// TestEntityVerdict_Reported_IsTrueForAGapAndForWhatNothingJudged verifies
// which verdicts leave a field on the list.
func TestEntityVerdict_Reported_IsTrueForAGapAndForWhatNothingJudged(t *testing.T) {
	cases := []struct {
		verdict EntityVerdict
		want    bool
	}{
		{verdict: EntityUnjudged, want: true},
		{verdict: EntitySent, want: true},
		{verdict: EntityNotSent},
		{verdict: EntityPublished},
		{verdict: EntityDeclared},
	}
	for _, testCase := range cases {
		t.Run(string(testCase.verdict), func(t *testing.T) {
			if got := testCase.verdict.reported(); got != testCase.want {
				t.Errorf("reported() = %t, want %t", got, testCase.want)
			}
		})
	}
}

// TestBuildReport_AJudgeThatAnswersEveryField_EmptiesTheMissingList runs the
// scope over the real tree with a judge that says GitLab sends none of the
// fields, and verifies the report moves each one from the missing list to the
// answered one: the summary counts every field the unjudged run reports as
// not sent, and -gaps-only drops the answered list while keeping the count.
func TestBuildReport_AJudgeThatAnswersEveryField_EmptiesTheMissingList(t *testing.T) {
	unjudged := cachedBuildReport(t, false).Summary.MissingOutputFields
	if unjudged == 0 {
		t.Fatal("the unjudged run reports no missing output field, so there is nothing to judge")
	}
	root, err := cmdutil.RepositoryRoot(".")
	if err != nil {
		t.Fatalf("repository root: %v", err)
	}
	notSent := func(string, string, string) EntityJudgment { return EntityJudgment{Verdict: EntityNotSent} }

	for _, gapsOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "every package", true: "gaps only"}[gapsOnly], func(t *testing.T) {
			rep, buildErr := buildReport(root, gapsOnly, notSent)
			if buildErr != nil {
				t.Fatalf("buildReport: %v", buildErr)
			}

			if rep.Summary.MissingOutputFields != 0 || rep.Summary.MissingOutputNotSent != unjudged {
				t.Errorf("missing = %d, not sent = %d; want 0 and the %d the unjudged run reports",
					rep.Summary.MissingOutputFields, rep.Summary.MissingOutputNotSent, unjudged)
			}
			wantListed := unjudged
			if gapsOnly {
				wantListed = 0
			}
			if len(rep.AnsweredByRecord) != wantListed {
				t.Errorf("answered list holds %d, want %d", len(rep.AnsweredByRecord), wantListed)
			}
		})
	}
}

// widgetGroup is an output type that publishes the id and title of the
// client-go struct it is converted from and leaves its color out.
func widgetGroup() outputGroup {
	output := makeStruct(structField{"ID", "id", tInt}, structField{"Title", "title", tString})
	result := makeStruct(
		structField{"ID", "id", tInt}, structField{"Title", "title", tString}, structField{"Color", "color", tString},
	)
	return outputGroup{
		mcpName: "WidgetOutput", mcpType: output,
		pairs: []structPair{{mcpName: "WidgetOutput", mcpType: output, sdkName: "v2.Widget", sdkType: result}},
	}
}
