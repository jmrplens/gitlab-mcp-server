// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// TestCheckBuildMarks_ABuildTakenForALicense_IsReported covers each way a
// rationale and a mark can disagree, and the agreements that report nothing.
func TestCheckBuildMarks_ABuildTakenForALicense_IsReported(t *testing.T) {
	const mounted = "mounted only by ee/lib/ee/api/members.rb: 404 on CE"
	tests := []struct {
		name      string
		marked    bool
		exception tierException
		want      string
	}{
		{"paid for the mount alone", false, tierException{tier: tierPremium, reason: mounted}, "nothing names what asks for the license"},
		{"paid, live, for the mount alone", false, tierException{tier: tierUltimate, reason: "404 on GitLab 19.0.1 CE"}, "graded ultimate"},
		{"paid with the license named", false, tierException{tier: tierPremium, reason: mounted, license: "a licensed feature"}, ""},
		{"paid by a page badge", false, tierException{tier: tierPremium, reason: "the section is Premium"}, ""},
		{"marked and paid", true, tierException{tier: tierPremium, reason: mounted, license: "a licensed feature"}, "which needs no license"},
		{"free for the mount without the mark", false, tierException{tier: tierFree, reason: mounted}, "not marked EnterpriseBuildOnly"},
		{"free for the mount with the mark", true, tierException{tier: tierFree, reason: mounted}, ""},
		{"free by the page", false, tierException{tier: tierFree, reason: "the section is Free"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actions := []actioncatalog.Action{{ID: "group.member", EnterpriseBuildOnly: tt.marked}}
			got := checkBuildMarks(actions, map[string]tierException{"group.member": tt.exception})
			if tt.want == "" {
				if len(got) != 0 {
					t.Errorf("checkBuildMarks() = %v, want nothing", got)
				}
				return
			}
			if len(got) != 1 || got[0].Action != "group.member" || !strings.Contains(got[0].Problem, tt.want) {
				t.Errorf("checkBuildMarks() = %v, want one finding of group.member that says %q", got, tt.want)
			}
		})
	}
}

// TestCheckBuildMarks_SeveralFindings_AreInActionOrder verifies the order of
// the findings, which come out of a map, and that an exception of an action the
// catalog does not hold is none of them.
func TestCheckBuildMarks_SeveralFindings_AreInActionOrder(t *testing.T) {
	exceptions := map[string]tierException{"e.gone": {tier: tierPremium, reason: "404 on CE"}}
	var actions []actioncatalog.Action
	want := []string{"a.one", "b.two", "c.three", "d.four"}
	for _, id := range want {
		exceptions[id] = tierException{tier: tierPremium, reason: "404 on CE"}
		actions = append(actions, actioncatalog.Action{ID: actioncatalog.ActionID(id)})
	}
	var got []string
	for _, finding := range checkBuildMarks(actions, exceptions) {
		got = append(got, finding.Action)
	}
	if !slices.Equal(got, want) {
		t.Errorf("findings are of %v, want %v", got, want)
	}
}

// TestAcceptedTierExceptions_TheCatalog_TakesNoBuildForALicense is the gate:
// every exception of this command agrees with the marks of the catalog this
// binary builds, and no license is named where the rationale asks for none.
func TestAcceptedTierExceptions_TheCatalog_TakesNoBuildForALicense(t *testing.T) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true})
	if err != nil {
		t.Fatalf("build the catalog: %v", err)
	}
	for _, finding := range checkBuildMarks(catalog.Actions(), acceptedTierExceptions) {
		t.Errorf("%s: %s", finding.Action, finding.Problem)
	}
	for id, exception := range acceptedTierExceptions {
		if exception.license != "" && !enterpriseMountReason.MatchString(exception.reason) {
			t.Errorf("%s names a license (%s) its rationale does not need", id, exception.license)
		}
	}
}

// buildTags are the values the schema filter reads of a build tag.
var buildTags = []string{
	toolutil.NeedsEnterpriseBuild, toolutil.NeedsRegistrationFeatures, toolutil.NeedsInstanceRegistrationFeatures,
	toolutil.NeedsGitLabDotCom, toolutil.NeedsGitLabDotComUltimate,
}

// tagProblems walks the fields of rt at every depth and returns what is wrong
// with their build tags: a value other than the ones the schema filter reads,
// which would leave the field offered to every instance without a word, or a
// tier beside it, which each of those values says already.
func tagProblems(rt reflect.Type, seen map[reflect.Type]bool) []string {
	for rt != nil && (rt.Kind() == reflect.Pointer || rt.Kind() == reflect.Slice || rt.Kind() == reflect.Map) {
		rt = rt.Elem()
	}
	if rt == nil || rt.Kind() != reflect.Struct || seen[rt] {
		return nil
	}
	seen[rt] = true
	var problems []string
	for field := range rt.Fields() {
		build, tagged := field.Tag.Lookup("build")
		if tagged && !slices.Contains(buildTags, build) {
			problems = append(problems, rt.String()+"."+field.Name+" has the build "+build)
		}
		if tier := field.Tag.Get("tier"); tagged && tier != "" {
			problems = append(problems, rt.String()+"."+field.Name+" has a build and the tier "+tier)
		}
		problems = append(problems, tagProblems(field.Type, seen)...)
	}
	return problems
}

// TestTagProblems_WrongTags_AreEachFound proves the walk the catalog is held to
// sees a wrong tag behind a pointer, a slice and a map, and stops at a type that
// contains itself.
func TestTagProblems_WrongTags_AreEachFound(t *testing.T) {
	type leaf struct {
		Value string `build:"premium"`
		Both  string `build:"ee" tier:"premium"`
		Fine  string `build:"ee"`
		Cloud string `build:"gitlab.com"`
	}
	type root struct {
		Self  *root
		Leafs map[string][]*leaf
	}
	got := tagProblems(reflect.TypeFor[root](), map[reflect.Type]bool{})
	if len(got) != 2 || !strings.HasSuffix(got[0], "Value has the build premium") || !strings.HasSuffix(got[1], "Both has a build and the tier premium") {
		t.Errorf("tagProblems() = %q, want the two wrong fields of leaf", got)
	}
}

// TestCatalogTypes_BuildTags_AreTheOnesTheFilterReads holds the build tag of
// every input and output of the catalog, nested members included.
func TestCatalogTypes_BuildTags_AreTheOnesTheFilterReads(t *testing.T) {
	catalog, err := tools.BuildActionCatalog(nil, tools.ActionCatalogOptions{Enterprise: true})
	if err != nil {
		t.Fatalf("build the catalog: %v", err)
	}
	seen := map[reflect.Type]bool{}
	for _, action := range catalog.Actions() {
		problems := slices.Concat(tagProblems(action.Route.InputType, seen), tagProblems(action.Route.OutputType, seen))
		for _, problem := range problems {
			t.Errorf("%s: %s", action.ID, problem)
		}
	}
	if len(seen) == 0 {
		t.Error("no type of the catalog was read")
	}
}
