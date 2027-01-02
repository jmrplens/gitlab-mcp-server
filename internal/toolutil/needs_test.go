// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// TestServesNeed_EachNeed_IsServedWhereGitLabGivesIt holds every need to the
// instances that have what it stands for: a registration feature is offered to
// an unlicensed self-managed Enterprise Edition and not to a free GitLab.com
// group, whose plan GitLab reads, and what GitLab keeps to GitLab.com is
// offered nowhere else, whatever the license.
func TestServesNeed_EachNeed_IsServedWhereGitLabGivesIt(t *testing.T) {
	type instance struct {
		name  string
		tier  edition.Tier
		build edition.Build
	}
	instances := []instance{
		{"Community Edition", edition.Free, edition.BuildCommunity},
		{"a build nobody read", edition.Free, edition.BuildUnknown},
		{"Enterprise Edition without a license", edition.Free, edition.BuildEnterprise},
		{"Premium", edition.Premium, edition.BuildUnknown},
		{"Ultimate", edition.Ultimate, edition.BuildEnterprise},
		{"GitLab.com Free", edition.Free, edition.BuildGitLabDotCom},
		{"GitLab.com Premium", edition.Premium, edition.BuildGitLabDotCom},
		{"GitLab.com Ultimate", edition.Ultimate, edition.BuildGitLabDotCom},
	}
	for needs, served := range map[string][]bool{
		"":                                {true, true, true, true, true, true, true, true},
		"premium":                         {false, false, false, true, true, false, true, true},
		"ultimate":                        {false, false, false, false, true, false, false, true},
		NeedsEnterpriseBuild:              {false, false, true, true, true, true, true, true},
		NeedsInstanceRegistrationFeatures: {false, false, true, true, true, true, true, true},
		NeedsRegistrationFeatures:         {false, false, true, true, true, false, true, true},
		NeedsGitLabDotCom:                 {false, false, false, false, false, true, true, true},
		NeedsGitLabDotComUltimate:         {false, false, false, false, false, false, false, true},
	} {
		for i, at := range instances {
			t.Run(needs+" on "+at.name, func(t *testing.T) {
				if got := ServesNeed(needs, at.tier, at.build); got != served[i] {
					t.Errorf("ServesNeed(%q, %s, %s) = %t, want %t", needs, at.tier, at.build, got, served[i])
				}
			})
		}
	}
}

// TestNeedsRefusal_SaysWhatIsTrueOfEachNeed pins what a refusal says of each
// need where it is not served: that no license gives a registration feature by
// itself, that nothing gives a self-managed instance what GitLab.com alone has,
// and one way out of Community Edition when a call asks for more than one. What
// one cause withholds is "it" or "them" by how many there are of it, and where
// there is another cause the clause names it.
func TestNeedsRefusal_SaysWhatIsTrueOfEachNeed(t *testing.T) {
	const (
		notDotCom        = "this instance is not GitLab.com"
		dotComAlone      = "GitLab serves it on GitLab.com alone, so nothing the operator changes gives it to this instance."
		bothDotComAlone  = "GitLab serves them on GitLab.com alone, so nothing the operator changes gives them to this instance."
		noBuild          = "this GitLab is Community Edition, which does not have "
		buildUnread      = "this server could not read whether this GitLab is Community or Enterprise Edition"
		registration     = "GitLab Enterprise Edition has it with a Premium or Ultimate license, or without one once an administrator turns on registration features."
		bothRegistration = "GitLab Enterprise Edition has them with a Premium or Ultimate license, or without one once an administrator turns on registration features."
	)
	community := edition.Served{Build: edition.BuildCommunity}
	enterprise := edition.Served{Tier: edition.Ultimate, Build: edition.BuildEnterprise}
	hosted := edition.Served{Build: edition.BuildGitLabDotCom}
	unread := edition.Served{}
	for _, tc := range []struct {
		name      string
		needs     []string
		served    edition.Served
		unknown   bool
		clauses   []string
		waysOut   []string
		tierAlone bool
	}{
		{
			name: "the build on Community Edition", needs: []string{NeedsEnterpriseBuild}, served: community,
			clauses: []string{noBuild + "it"}, waysOut: []string{"GitLab Enterprise Edition has it, without a license as well."},
		},
		{
			name: "the build twice on Community Edition", needs: []string{NeedsEnterpriseBuild, NeedsEnterpriseBuild}, served: community,
			clauses: []string{noBuild + "them"}, waysOut: []string{"GitLab Enterprise Edition has them, without a license as well."},
		},
		{
			name: "a registration feature on Community Edition", needs: []string{NeedsRegistrationFeatures}, served: community,
			clauses: []string{noBuild + "it"}, waysOut: []string{registration},
		},
		{
			name: "one asked of the instance", needs: []string{NeedsInstanceRegistrationFeatures, NeedsEnterpriseBuild}, served: community,
			clauses: []string{noBuild + "them"}, waysOut: []string{bothRegistration},
		},
		{
			name: "a tier and two needs of the build on Community Edition", needs: []string{NeedsEnterpriseBuild, "premium", NeedsRegistrationFeatures}, served: community,
			clauses: []string{SessionTierClause(community)}, waysOut: []string{"GitLab Enterprise Edition has them with a license for that tier."},
		},
		{
			name: "a registration feature while nobody read the build", needs: []string{NeedsRegistrationFeatures}, served: unread,
			clauses: []string{buildUnread}, waysOut: []string{BuildWayOut(edition.BuildUnknown, "it")},
		},
		{
			name: "a tier and the build while nobody read the build", needs: []string{NeedsEnterpriseBuild, "ultimate"}, served: unread,
			clauses: []string{SessionTierClause(unread), buildUnread},
			waysOut: []string{`For "second": ` + TierWayOut(unread, "it"), `For "first": ` + BuildWayOut(edition.BuildUnknown, "it")},
		},
		{
			name: "a registration feature on a free GitLab.com group", needs: []string{NeedsRegistrationFeatures}, served: hosted,
			clauses: []string{SessionTierClause(hosted)}, waysOut: []string{TierWayOut(hosted, "it")}, tierAlone: true,
		},
		{
			name: "two features on a free GitLab.com group", needs: []string{NeedsRegistrationFeatures, "premium"}, served: hosted,
			clauses: []string{SessionTierClause(hosted)}, waysOut: []string{TierWayOut(hosted, "them")}, tierAlone: true,
		},
		{
			name: "GitLab.com alone on a licensed instance", needs: []string{NeedsGitLabDotCom, NeedsGitLabDotComUltimate}, served: enterprise,
			clauses: []string{notDotCom}, waysOut: []string{bothDotComAlone},
		},
		{
			name: "GitLab.com alone where nothing said what the session is", needs: []string{NeedsGitLabDotCom}, unknown: true,
			clauses: []string{notDotCom}, waysOut: []string{dotComAlone},
		},
		{
			name: "Ultimate of GitLab.com there", needs: []string{NeedsGitLabDotComUltimate}, served: hosted,
			clauses: []string{SessionTierClause(hosted)}, waysOut: []string{TierWayOut(hosted, "it")}, tierAlone: true,
		},
		{
			name: "Ultimate of GitLab.com where nothing said what the session is", needs: []string{NeedsGitLabDotComUltimate}, unknown: true,
			clauses: []string{"this session's tier does not serve it"}, waysOut: []string{"If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier."}, tierAlone: true,
		},
		{
			name: "GitLab.com alone and the build on Community Edition", needs: []string{NeedsGitLabDotCom, NeedsEnterpriseBuild}, served: community,
			clauses: []string{noBuild + `"second"`, notDotCom},
			waysOut: []string{`For "second": ` + BuildWayOut(edition.BuildCommunity, "it"), `For "first": ` + dotComAlone},
		},
		{
			name: "a cause that covers another names both in the order of the call", served: community,
			needs:   []string{NeedsEnterpriseBuild, NeedsGitLabDotCom, NeedsRegistrationFeatures},
			clauses: []string{noBuild + `"first" and "third"`, notDotCom},
			waysOut: []string{`For "first" and "third": ` + bothRegistration, `For "second": ` + dotComAlone},
		},
		{
			name: "a tier and GitLab.com alone where nothing said what the session is", unknown: true,
			needs:   []string{"premium", NeedsGitLabDotCom},
			clauses: []string{`this session's tier does not serve "first"`, notDotCom},
			waysOut: []string{
				`For "first": If the instance is licensed for it, ask the operator to configure the tier it has with GITLAB_MCP_TIER or --tier.`,
				`For "second": ` + dotComAlone,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clauses, waysOut, tierAlone := NeedsRefusal(tc.needs, []string{"first", "second", "third"}, tc.served, !tc.unknown)
			if strings.Join(clauses, "|") != strings.Join(tc.clauses, "|") {
				t.Errorf("clauses = %q, want %q", clauses, tc.clauses)
			}
			if strings.Join(waysOut, "|") != strings.Join(tc.waysOut, "|") {
				t.Errorf("ways out = %q, want %q", waysOut, tc.waysOut)
			}
			if tierAlone != tc.tierAlone {
				t.Errorf("tier alone = %t, want %t", tierAlone, tc.tierAlone)
			}
		})
	}
}

// TestTierRequired_NamesEachNeed pins how every refusal names a need.
func TestTierRequired_NamesEachNeed(t *testing.T) {
	const registration = "GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on"
	for needs, want := range map[string]string{
		"premium":                         "GitLab Premium or Ultimate",
		"ultimate":                        "GitLab Ultimate",
		NeedsEnterpriseBuild:              "GitLab Enterprise Edition",
		NeedsRegistrationFeatures:         registration,
		NeedsInstanceRegistrationFeatures: registration,
		NeedsGitLabDotCom:                 "GitLab.com",
		NeedsGitLabDotComUltimate:         "GitLab.com with GitLab Ultimate",
	} {
		t.Run(needs, func(t *testing.T) {
			if got := TierRequired(needs); got != want {
				t.Errorf("TierRequired(%q) = %q, want %q", needs, got, want)
			}
		})
	}
}

// TestAsRegistrationFeature_MarksTheSpecAndSaysTheCondition verifies that the
// mark comes with the tier and with the condition in both texts, ahead of what
// the action returns, which the description may not say.
func TestAsRegistrationFeature_MarksTheSpecAndSaysTheCondition(t *testing.T) {
	for _, tc := range []struct{ name, description, want string }{
		{name: "what it returns", description: "Get it. Returns: it. See also: gitlab_other.", want: "Get it. " + registrationCondition + " Never fires. Returns: it. See also: gitlab_other."},
		{name: "nothing more", description: "Get it.", want: "Get it. " + registrationCondition + " Never fires."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := NewActionSpec("mirror", ActionRoute{}, ActionSpecOptions{Usage: "Use it.", IndividualTool: IndividualToolSpec{Description: tc.description}}).AsRegistrationFeature("Never fires.")
			if spec.Edition != "premium" || !spec.RegistrationFeatures {
				t.Errorf("edition %q, marked %t, want premium and marked", spec.Edition, spec.RegistrationFeatures)
			}
			if want := "Use it. " + registrationCondition + " Never fires."; spec.Usage != want {
				t.Errorf("Usage = %q, want %q", spec.Usage, want)
			}
			if spec.IndividualTool.Description != tc.want {
				t.Errorf("Description = %q, want %q", spec.IndividualTool.Description, tc.want)
			}
		})
	}
}

// TestActionSpecValidate_RegistrationFeatures_NeedATierToo verifies that the
// mark goes with the tier that serves the action otherwise, never on one that
// GitLab.com alone serves, and that it survives a rebuild of the spec.
func TestActionSpecValidate_RegistrationFeatures_NeedATierToo(t *testing.T) {
	marked := NewActionSpec("mirror", ActionRoute{}, ActionSpecOptions{RegistrationFeatures: true, Edition: "premium"})
	if err := marked.Validate(); err != nil {
		t.Errorf("a marked paid action is refused: %v", err)
	}
	if !actionSpecOptionsFromSpec(marked).RegistrationFeatures {
		t.Error("a rebuilt spec loses the mark")
	}
	for name, opts := range map[string]ActionSpecOptions{
		"no tier":    {RegistrationFeatures: true},
		"GitLab.com": {RegistrationFeatures: true, Edition: "premium", GitLabDotComOnly: true},
	} {
		t.Run(name, func(t *testing.T) {
			if err := NewActionSpec("mirror", ActionRoute{}, opts).Validate(); err == nil || !strings.Contains(err.Error(), "registration feature") {
				t.Errorf("Validate() = %v, want the mark refused", err)
			}
		})
	}
}
