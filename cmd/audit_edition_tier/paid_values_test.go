// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"reflect"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// valueCatalog is a catalog of one action called id, whose schema holds
// properties and whose route says needs.
func valueCatalog(t *testing.T, id string, properties map[string]any, needs map[string]string) *actioncatalog.Catalog {
	t.Helper()
	action := describedAction("widget", id, "widgets", properties)
	action.Route.MemberNeeds = needs
	return schemaCatalog(t, "widget", action)
}

// enumOf is a property closed to values.
func enumOf(values ...any) map[string]any { return map[string]any{"enum": values} }

// TestCheckPaidValues_EachRule_IsReadFromTheCatalogs drives each way a value
// of a closed list can be offered to an instance that lacks it, and each way it
// is not a finding: its own route withholds it, the table keeps it, or nothing
// gives it away.
func TestCheckPaidValues_EachRule_IsReadFromTheCatalogs(t *testing.T) {
	const word = "it names a licensed feature, and neither its route nor everyInstanceValues says what it needs"
	for _, tc := range []struct {
		name       string
		properties map[string]any
		needs      map[string]string
		elsewhere  map[string]string
		kept       map[string]string
		want       []paidValueFinding
		stale      []staleValueDeclaration
	}{
		{name: "nothing gives it away", properties: map[string]any{"sort": enumOf("asc", "desc")}},
		{
			name: "a word of a licensed feature", properties: map[string]any{"sort": enumOf("asc", "WEIGHT_ASC")},
			want: []paidValueFinding{{"widget.list", "sort", "WEIGHT_ASC", "free", word}},
		},
		{
			name: "in the entries of a list, below an object", properties: map[string]any{
				"links": map[string]any{"properties": map[string]any{"kinds": map[string]any{"items": enumOf("epic")}}},
			},
			want: []paidValueFinding{{"widget.list", "links.kinds[]", "epic", "free", word}},
		},
		{
			name: "its own route says it needs a tier it is offered below", properties: map[string]any{"level": enumOf(float64(5))},
			needs: map[string]string{"level=5": "ultimate"},
			want: []paidValueFinding{
				{"widget.list", "level", "5", "free", "its route says it needs ultimate"},
				{"widget.list", "level", "5", "premium", "its route says it needs ultimate"},
			},
		},
		{
			name: "its own route says it needs the build alone", properties: map[string]any{"slug": enumOf("google-cloud")},
			needs: map[string]string{"slug=google-cloud": toolutil.NeedsEnterpriseBuild},
		},
		{
			name: "its own route says registration features open it", properties: map[string]any{"slug": enumOf("github")},
			needs: map[string]string{"slug=github": toolutil.NeedsRegistrationFeatures},
		},
		{
			name: "another action gives it to GitLab.com alone", properties: map[string]any{"slug": enumOf("calendar")},
			elsewhere: map[string]string{"slug=calendar": toolutil.NeedsGitLabDotComUltimate},
			want: []paidValueFinding{
				{"widget.list", "slug", "calendar", "free", "another action's route says the value needs gitlab.com-ultimate, and this one's says nothing of it"},
				{"widget.list", "slug", "calendar", "premium", "another action's route says the value needs gitlab.com-ultimate, and this one's says nothing of it"},
			},
		},
		{
			name: "another action withholds it", properties: map[string]any{"state": enumOf("held")},
			elsewhere: map[string]string{"filters.state[]=held": "premium"},
			want: []paidValueFinding{{
				"widget.list", "state", "held", "free",
				"another action's route says the value needs premium, and this one's says nothing of it",
			}},
		},
		{
			name: "kept with a reason", properties: map[string]any{"type": map[string]any{"items": enumOf("epic")}},
			kept: map[string]string{"type=epic": "Community Edition has it."},
		},
		{
			name: "kept without a reason and kept for nothing", properties: map[string]any{"type": enumOf("epic")},
			kept: map[string]string{"type=epic": " ", "type=gone": "Community Edition has it."},
			stale: []staleValueDeclaration{
				{"type=epic", "it gives no reason"}, {"type=gone", "no action offers the value below Ultimate"},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offering := valueCatalog(t, "list", tc.properties, tc.needs)
			catalogs := tierCatalogs{offering, offering, valueCatalog(t, "other", nil, tc.elsewhere)}
			findings, stale := checkPaidValues(catalogs, tc.kept)
			if !reflect.DeepEqual(findings, tc.want) {
				t.Errorf("findings = %+v, want %+v", findings, tc.want)
			}
			if !reflect.DeepEqual(stale, tc.stale) {
				t.Errorf("stale = %+v, want %+v", stale, tc.stale)
			}
		})
	}
}

// TestCheckPaidValues_TheCatalog_OffersNoTierWhatItLacks is the gate: every
// value of a closed list the server offers below Ultimate either says what it
// needs, and is offered only where the instance has it, or is one
// [everyInstanceValues] keeps with a reason, and no entry of that table is
// stale.
func TestCheckPaidValues_TheCatalog_OffersNoTierWhatItLacks(t *testing.T) {
	findings, stale := checkPaidValues(realTierCatalogs(t), everyInstanceValues)
	for _, finding := range findings {
		t.Errorf("%s offers %s=%s at %s: %s", finding.Action, finding.Param, finding.Value, finding.OfferedAt, finding.Problem)
	}
	for _, declaration := range stale {
		t.Errorf("everyInstanceValues[%q] is stale: %s", declaration.declaration, declaration.reason)
	}
}
