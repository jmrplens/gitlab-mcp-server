// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

import (
	"regexp"
	"slices"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/actioncatalog"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// paidValueFinding is a value of a closed list a tier is offered, for a
// parameter spelled with its place below the root, that nothing says it has.
type paidValueFinding struct {
	Action    string `json:"action"`
	Param     string `json:"param"`
	Value     string `json:"value"`
	OfferedAt string `json:"offered_at"`
	Problem   string `json:"problem"`
}

// staleValueDeclaration is an entry of [everyInstanceValues] no list answers to.
type staleValueDeclaration struct{ declaration, reason string }

// paidFeatureWord matches a word GitLab names a feature with that a license or
// the Enterprise Edition build gives. A value that holds one and is offered to
// an instance without a license is read against GitLab's source, and either
// needs what [toolutil.ActionRoute.WithMemberNeeds] then says of it or is one
// every instance has, which [everyInstanceValues] says.
var paidFeatureWord = regexp.MustCompile(`(?i)weight|epic|iteration|health|block|vulnerab|scan|dast|sast|fuzz|secret_detection|duo|merge_train|security|okr|objective|key_result|requirement|test_case|geo|embedding|premium|ultimate|approval|policy|compliance|orbit|elastic|zoekt|advanced|license|guardian|github|google|workday|virtual_registry|ai_features`)

// Reasons. Each is one literal, as every declaration table here writes its
// reasons.
const (
	reasonTodoApproval      = "Community Edition's Todo::ACTION_NAMES holds approval_required (app/models/todo.rb at v19.7.0-ee), so its route takes the filter."
	reasonReportFileType    = "Community Edition's Enums::Ci::JobArtifact holds the type (app/models/concerns/enums/ci/job_artifact.rb at v19.7.0-ee) and its runner uploads the report on any tier; what a license gives is the page that reads it."
	reasonPipelineSource    = "Community Edition's Enums::Ci::Pipeline.sources holds the source (app/models/concerns/enums/ci/pipeline.rb at v19.7.0-ee), so its route takes the filter, and GitLab's pages give the value no tier."
	reasonTokenScope        = "Community Edition's Gitlab::Auth holds the scope among the ones a token takes (lib/gitlab/auth.rb at v19.7.0-ee), and which of them an instance refuses depends on its settings, which the error of the create says."
	reasonSecurityManager   = "Community Edition's Gitlab::Access defines the role (lib/gitlab/access.rb:17 at v19.7.0-ee) and grants it like any other."
	reasonGooglePlay        = "Google Play is an integration of Community Edition (app/models/integrations/google_play.rb at v19.7.0-ee)."
	reasonLicenseTemplate   = "The templates of a LICENSE file, which every instance has; it says nothing of a GitLab license."
	reasonBlockedDeployment = "Community Edition's Deployment statuses hold blocked (app/models/deployment.rb at v19.7.0-ee), and its route takes the filter."
	reasonDuoFeature        = "The parameter that takes the value is offered to an Enterprise Edition build alone, and GitLab keeps it on a Free namespace with GitLab Credits (reasonDuoNeedsAPaidTierOrAnAddOn)."
)

// everyInstanceValues are the values [paidFeatureWord] matches that every
// instance offered their parameter has, keyed "param=value" by the name of the
// parameter, with the GitLab source that says so. An entry no list answers to
// is stale.
var everyInstanceValues = map[string]string{
	"action=approval_required": reasonTodoApproval,

	"file_type=api_fuzzing":            reasonReportFileType,
	"file_type=cluster_image_scanning": reasonReportFileType,
	"file_type=container_scanning":     reasonReportFileType,
	"file_type=dast":                   reasonReportFileType,
	"file_type=dependency_scanning":    reasonReportFileType,
	"file_type=license_scanning":       reasonReportFileType,
	"file_type=requirements":           reasonReportFileType,
	"file_type=requirements_v2":        reasonReportFileType,
	"file_type=sast":                   reasonReportFileType,
	"file_type=secret_detection":       reasonReportFileType,

	"min_access_level=SECURITY_MANAGER": reasonSecurityManager,

	"source=dependency_management_security_update": reasonPipelineSource,
	"source=duo_workflow":                          reasonPipelineSource,
	"source=ondemand_dast_scan":                    reasonPipelineSource,
	"source=ondemand_dast_validation":              reasonPipelineSource,
	"source=pipeline_execution_policy_schedule":    reasonPipelineSource,
	"source=security_orchestration_policy":         reasonPipelineSource,

	"scopes=ai_features":            reasonTokenScope,
	"scopes=mcp_orbit":              reasonTokenScope,
	"scopes=read_virtual_registry":  reasonTokenScope,
	"scopes=write_virtual_registry": reasonTokenScope,

	"slug=google-play":            reasonGooglePlay,
	"template_type=licenses":      reasonLicenseTemplate,
	"status=blocked":              reasonBlockedDeployment,
	"features=duo_agent_platform": reasonDuoFeature,
	"features=duo_classic":        reasonDuoFeature,
}

// offeredValue is one value of a closed list an action's schema offers, the
// place of its parameter spelled as [toolutil.ActionRoute.MemberNeeds] spells
// one.
type offeredValue struct{ param, value string }

// path is how a route names the value ([toolutil.ValuePath]).
func (v offeredValue) path() string { return toolutil.ValuePath(v.param, v.value) }

// declaration is the key of the value in [everyInstanceValues]: the name of the
// parameter alone, since what a value needs follows the list it is of rather
// than the object that holds it.
func (v offeredValue) declaration() string {
	name := v.param[strings.LastIndex(v.param, ".")+1:]
	return toolutil.ValuePath(strings.TrimSuffix(name, "[]"), v.value)
}

// offeredValues lists the values of every closed list in schema, an input
// schema or the schema of an object at the place prefix gives.
func offeredValues(schema map[string]any, prefix string) []offeredValue {
	var values []offeredValue
	properties, _ := schema["properties"].(map[string]any)
	for name, raw := range properties {
		property, _ := raw.(map[string]any)
		place := prefix + name
		for property != nil {
			enum, _ := property["enum"].([]any)
			for _, value := range enum {
				values = append(values, offeredValue{place, toolutil.SpelledValue(value)})
			}
			values = append(values, offeredValues(property, place+".")...)
			property, _ = property["items"].(map[string]any)
			place += "[]"
		}
	}
	return values
}

// checkPaidValues holds the closed lists the actions offer at Free and at
// Premium to what the routes say each value needs. A value is a finding when
//
//   - it is offered to a tier below the one its own route says it needs;
//   - another action's route says the same value of a parameter of the same name
//     needs what this tier does not have, and this one says nothing of it, which
//     is how a new action over a list already read would offer the value;
//   - at Free, it holds a word of a licensed feature ([paidFeatureWord]) and
//     neither its route nor kept says anything of it, which is how a value of a
//     list nobody read would.
//
// What it cannot see is a value of a list no other action withholds and no word
// gives away, a value a description states in prose, and one whose need is
// wrong rather than missing. The catalogs are the ones the report is built
// over, whose Free one is an Enterprise Edition build's; that a value which
// needs that build is withheld from Community Edition is held by the catalog's
// own tests.
func checkPaidValues(catalogs tierCatalogs, kept map[string]string) (findings []paidValueFinding, stale []staleValueDeclaration) {
	elsewhere := map[string]string{}
	for _, action := range catalogs[tierUltimate].Actions() {
		for path, need := range action.Route.MemberNeeds {
			if param, value, isValue := toolutil.CutValuePath(path); isValue {
				elsewhere[offeredValue{param, value}.declaration()] = need
			}
		}
	}
	answered := map[string]bool{}
	for _, at := range []tier{tierFree, tierPremium} {
		for _, action := range catalogs[at].Actions() {
			for _, value := range offeredValues(action.Route.InputSchema, "") {
				if _, everywhere := kept[value.declaration()]; everywhere {
					answered[value.declaration()] = true
					continue
				}
				if problem := valueProblem(at, action, value, elsewhere); problem != "" {
					findings = append(findings, paidValueFinding{string(action.ID), value.param, value.value, at.String(), problem})
				}
			}
		}
	}
	for declaration, reason := range kept {
		switch {
		case strings.TrimSpace(reason) == "":
			stale = append(stale, staleValueDeclaration{declaration, "it gives no reason"})
		case !answered[declaration]:
			stale = append(stale, staleValueDeclaration{declaration, "no action offers the value below Ultimate"})
		}
	}
	slices.SortFunc(findings, func(a, b paidValueFinding) int {
		return strings.Compare(a.Action+" "+a.Param+" "+a.Value+" "+a.OfferedAt, b.Action+" "+b.Param+" "+b.Value+" "+b.OfferedAt)
	})
	slices.SortFunc(stale, func(a, b staleValueDeclaration) int { return strings.Compare(a.declaration, b.declaration) })
	return findings, stale
}

// servedAt reports whether the catalog read for at, that of a self-managed
// Enterprise Edition instance, may offer what asks for need.
func servedAt(at tier, need string) bool {
	return toolutil.ServesNeed(need, edition.TierFromEdition(at.String()), edition.BuildEnterprise)
}

// valueProblem says why at should not be offered value of action, or returns ""
// ([checkPaidValues]). elsewhere is what the routes of the whole catalog say
// each value needs.
func valueProblem(at tier, action actioncatalog.Action, value offeredValue, elsewhere map[string]string) string {
	if need, declared := action.Route.MemberNeeds[value.path()]; declared {
		if !servedAt(at, need) {
			return "its route says it needs " + need
		}
		return ""
	}
	if need := elsewhere[value.declaration()]; need != "" && !servedAt(at, need) {
		return "another action's route says the value needs " + need + ", and this one's says nothing of it"
	}
	if at == tierFree && paidFeatureWord.MatchString(value.value) {
		return "it names a licensed feature, and neither its route nor everyInstanceValues says what it needs"
	}
	return ""
}
