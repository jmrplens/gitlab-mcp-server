// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The five changes answer with the finding they changed, read whole with
// [changedFindingSelection]. Each names the project besides the finding: GitLab
// looks a UUID up across every project the instance has when none is named,
// and requires the project of a fine-grained token, whose grant is one
// project's.

const mutationConfirm = `
mutation($projectPath: ID!, $uuid: String!, $comment: String) {
  securityFindingConfirm(input: {projectPath: $projectPath, uuid: $uuid, comment: $comment}) {
    securityFinding {` + changedFindingSelection + `
    }
    errors
  }
}
`

const mutationResolve = `
mutation($projectPath: ID!, $uuid: String!, $comment: String) {
  securityFindingResolve(input: {projectPath: $projectPath, uuid: $uuid, comment: $comment}) {
    securityFinding {` + changedFindingSelection + `
    }
    errors
  }
}
`

const mutationRevert = `
mutation($projectPath: ID!, $uuid: String!, $comment: String) {
  securityFindingRevertToDetected(input: {projectPath: $projectPath, uuid: $uuid, comment: $comment}) {
    securityFinding {` + changedFindingSelection + `
    }
    errors
  }
}
`

const mutationDismiss = `
mutation($projectPath: ID!, $uuid: String!, $comment: String, $dismissalReason: VulnerabilityDismissalReason) {
  securityFindingDismiss(input: {projectPath: $projectPath, uuid: $uuid, comment: $comment, dismissalReason: $dismissalReason}) {
    securityFinding {` + changedFindingSelection + `
    }
    errors
  }
}
`

const mutationSeverityOverride = `
mutation($projectPath: ID!, $uuid: String!, $severity: VulnerabilitySeverity!) {
  securityFindingSeverityOverride(input: {projectPath: $projectPath, uuid: $uuid, severity: $severity}) {
    securityFinding {` + changedFindingSelection + `
    }
    errors
  }
}
`

const (
	// maintainerRefusal is what to look at when GitLab refuses a change to a
	// finding's state or severity.
	maintainerRefusal = "changing a finding needs the Maintainer or the Security Manager role in the project, or a custom role with the permission, and GitLab Ultimate; " +
		"check project_path with project.get and uuid with security_finding.list"

	// needsProjectPath names the GitLab whose finding mutations first take the
	// project, and olderThanProjectPath adds what to use before it.
	needsProjectPath     = "this action needs GitLab 19.7, the first whose mutation takes the finding's project"
	olderThanProjectPath = needsProjectPath + ". " + actOnVulnerability

	// olderThanConfirm is the same for the two mutations GitLab 19.6 added.
	olderThanConfirm = "this action needs GitLab 19.6, which added its mutation. " + actOnVulnerability

	// actOnVulnerability is what an older GitLab offers for a finding that
	// became a vulnerability, which one of a branch not merged yet has not.
	actOnVulnerability = "On an older GitLab act on the vulnerability a finding became, whose vulnerability_id security_finding.list answers: " +
		"vulnerability.confirm, vulnerability.dismiss, vulnerability.resolve and vulnerability.revert take it"
)

// The operations of the five changes.
var (
	confirmOperation  = changeOperation("security_finding_state_confirm", "securityFindingConfirm", olderThanConfirm, "")
	resolveOperation  = changeOperation("security_finding_state_resolve", "securityFindingResolve", olderThanConfirm, "")
	revertOperation   = changeOperation("security_finding_state_revert", "securityFindingRevertToDetected", olderThanProjectPath, "")
	dismissOperation  = changeOperation("security_finding_state_dismiss", "securityFindingDismiss", olderThanProjectPath, "")
	severityOperation = changeOperation("security_finding_detected_severity_replace", "securityFindingSeverityOverride", olderThanProjectPath,
		// The mutation raises rather than answers when the feature is hidden
		// (ee/app/graphql/mutations/security/finding/severity_override.rb).
		// Its service also raises while it words why the finding could not be
		// looked up, its report gone among the reasons, because it reads that
		// text as a list of validation errors (lookup_error in
		// ee/app/services/security/findings/severity_override_service.rb).
		// The endpoint turns either into a 500 that says nothing.
		"the likely cause is that an administrator has hidden severity overrides for the top-level group "+
			"with the hide_vulnerability_severity_override feature flag, and then no severity can be changed; "+
			"another is that the security report the finding came from is no longer available, and then a newer pipeline's finding is the one to change")
)

// changeOperation is one of the five changes: who may make them and what they
// answer is the same for all.
func changeOperation(name, field, older, serverError string) operation {
	return operation{
		name: name, field: field, refusal: maintainerRefusal, older: older, serverError: serverError,
		object: "finding", check: "read the finding with security_finding.get",
	}
}

// maxCommentRunes is the longest comment GitLab records on a state change, in
// characters (Vulnerabilities::StateTransition::COMMENT_MAX_LENGTH,
// ee/app/models/vulnerabilities/state_transition.rb).
const maxCommentRunes = 50_000

// dismissalReasons is the VulnerabilityDismissalReason enum. The package's
// tests hold it to the pinned schema.
var dismissalReasons = []string{"ACCEPTABLE_RISK", "FALSE_POSITIVE", "MITIGATING_CONTROL", "NOT_APPLICABLE", "USED_IN_TESTS"}

// StateChangeInput is the input for confirming a finding, resolving it or
// taking it back to detected.
type StateChangeInput struct {
	ProjectPath string  `json:"project_path" jsonschema:"Full path of the project the finding belongs to (e.g. my-group/my-project),required"`
	UUID        string  `json:"uuid" jsonschema:"UUID of the finding as security_finding.list answers it,required"`
	Comment     *string `json:"comment,omitempty" jsonschema:"Why the state changes, at most 50,000 characters. GitLab records it with the change in the state history of the finding's vulnerability. A finding already in that state does not change, and its comment is dropped"`
}

// DismissInput is the input for dismissing a finding.
type DismissInput struct {
	ProjectPath     string  `json:"project_path" jsonschema:"Full path of the project the finding belongs to (e.g. my-group/my-project),required"`
	UUID            string  `json:"uuid" jsonschema:"UUID of the finding as security_finding.list answers it,required"`
	Comment         *string `json:"comment,omitempty" jsonschema:"Why the finding is dismissed, at most 50,000 characters. On a finding already dismissed it replaces the comment GitLab holds, and an empty one removes it"`
	DismissalReason *string `json:"dismissal_reason,omitempty" jsonschema:"Dismissal reason: ACCEPTABLE_RISK, FALSE_POSITIVE, MITIGATING_CONTROL, NOT_APPLICABLE, USED_IN_TESTS. A finding already dismissed keeps its reason when this is left out, and an empty value is refused"`
}

// SeverityOverrideInput is the input for changing the severity of a finding.
type SeverityOverrideInput struct {
	ProjectPath string `json:"project_path" jsonschema:"Full path of the project the finding belongs to (e.g. my-group/my-project),required"`
	UUID        string `json:"uuid" jsonschema:"UUID of the finding as security_finding.list answers it,required"`
	Severity    string `json:"severity" jsonschema:"Severity the finding should have: CRITICAL, HIGH, MEDIUM, LOW, INFO, UNKNOWN,required"`
}

// StateChangeOutput is the finding a state or severity change answered with.
type StateChangeOutput struct {
	toolutil.HintableOutput
	FindingDetail

	// partial is GitLab's account of a finding it answered in part, as
	// [ListOutput.partial] is of a page.
	partial string
}

// gqlFindingPayload is the result shape the five changes share. The finding is
// a pointer so that a change GitLab ran and answered without it is told apart
// from one that answered it.
type gqlFindingPayload struct {
	SecurityFinding *gqlFindingDetail `json:"securityFinding"`
	Errors          []string          `json:"errors"`
}

// findingVars builds the two variables every mutation that names a finding by
// its project's path takes, and refuses one that is missing.
func findingVars(op operation, projectPath, uuid string) (map[string]any, error) {
	if projectPath == "" {
		return nil, toolutil.ErrRequiredString(op.name, "project_path")
	}
	if uuid == "" {
		return nil, toolutil.ErrRequiredString(op.name, "uuid")
	}
	return map[string]any{"projectPath": projectPath, "uuid": uuid}, nil
}

// setComment adds the comment when the caller gave one, an empty one included:
// GitLab tells a comment left out from an empty one on a finding already
// dismissed, where the first keeps what it holds and the second removes it.
func setComment(op operation, vars map[string]any, comment *string) error {
	if comment == nil {
		return nil
	}
	if length := utf8.RuneCountInString(*comment); length > maxCommentRunes {
		return fmt.Errorf("%s: comment is %d characters long, and GitLab takes at most %d", op.name, length, maxCommentRunes)
	}
	vars["comment"] = *comment
	return nil
}

// changeFinding sends one of the five changes and reads the finding back.
func changeFinding(ctx context.Context, client *gitlabclient.Client, op operation, document string, vars map[string]any) (StateChangeOutput, error) {
	payload, partial, err := runMutation(ctx, client, op, document, vars, func(p *gqlFindingPayload) (held bool, refusals []string) {
		return p.SecurityFinding != nil, p.Errors
	})
	if err != nil {
		return StateChangeOutput{}, err
	}
	var out StateChangeOutput
	out.FindingDetail, out.partial = payload.SecurityFinding.output(op, partial)
	return out, nil
}

// changeState sends one of the three changes that take a comment alone.
func changeState(ctx context.Context, client *gitlabclient.Client, op operation, document string, input StateChangeInput) (StateChangeOutput, error) {
	vars, err := findingVars(op, input.ProjectPath, input.UUID)
	if err != nil {
		return StateChangeOutput{}, err
	}
	if commentErr := setComment(op, vars, input.Comment); commentErr != nil {
		return StateChangeOutput{}, commentErr
	}
	return changeFinding(ctx, client, op, document, vars)
}

// Confirm confirms a finding, creating its vulnerability when it has none.
func Confirm(ctx context.Context, client *gitlabclient.Client, input StateChangeInput) (StateChangeOutput, error) {
	return changeState(ctx, client, confirmOperation, mutationConfirm, input)
}

// Resolve resolves a finding, creating its vulnerability when it has none.
func Resolve(ctx context.Context, client *gitlabclient.Client, input StateChangeInput) (StateChangeOutput, error) {
	return changeState(ctx, client, resolveOperation, mutationResolve, input)
}

// Revert takes a finding back to detected. One that never became a
// vulnerability is detected already, and GitLab answers it unchanged.
func Revert(ctx context.Context, client *gitlabclient.Client, input StateChangeInput) (StateChangeOutput, error) {
	return changeState(ctx, client, revertOperation, mutationRevert, input)
}

// Dismiss dismisses a finding, creating its vulnerability when it has none, or
// replaces the reason and the comment of one already dismissed.
func Dismiss(ctx context.Context, client *gitlabclient.Client, input DismissInput) (StateChangeOutput, error) {
	vars, err := findingVars(dismissOperation, input.ProjectPath, input.UUID)
	if err != nil {
		return StateChangeOutput{}, err
	}
	if commentErr := setComment(dismissOperation, vars, input.Comment); commentErr != nil {
		return StateChangeOutput{}, commentErr
	}
	// An empty reason is refused like any other value outside the enum: dropped,
	// it would leave a finding already dismissed with the reason it had and
	// report the change as made.
	if input.DismissalReason != nil {
		if !slices.Contains(dismissalReasons, *input.DismissalReason) {
			return StateChangeOutput{}, fmt.Errorf("%s: %w", dismissOperation.name, toolutil.ErrInvalidEnum("dismissal_reason", *input.DismissalReason, dismissalReasons))
		}
		vars["dismissalReason"] = *input.DismissalReason
	}
	return changeFinding(ctx, client, dismissOperation, mutationDismiss, vars)
}

// SeverityOverride changes the severity of a finding and of its vulnerability,
// which GitLab creates when there is none.
func SeverityOverride(ctx context.Context, client *gitlabclient.Client, input SeverityOverrideInput) (StateChangeOutput, error) {
	vars, err := findingVars(severityOperation, input.ProjectPath, input.UUID)
	if err != nil {
		return StateChangeOutput{}, err
	}
	if input.Severity == "" {
		return StateChangeOutput{}, toolutil.ErrRequiredString(severityOperation.name, "severity")
	}
	if !slices.Contains(findingSeverities, input.Severity) {
		return StateChangeOutput{}, fmt.Errorf("%s: %w", severityOperation.name, toolutil.ErrInvalidEnum("severity", input.Severity, findingSeverities))
	}
	vars["severity"] = input.Severity
	return changeFinding(ctx, client, severityOperation, mutationSeverityOverride, vars)
}
