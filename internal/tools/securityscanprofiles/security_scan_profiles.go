// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityscanprofiles

import (
	"context"
	"errors"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// gidPrefix is the leading token of a GitLab GraphQL global ID. Callers may
// pass a security scan profile identifier (a numeric database ID or one of
// [DefaultProfileNames]) or a fully formed global ID; the former is wrapped
// with [gl.SecurityScanProfileGID].
const gidPrefix = "gid://"

// DefaultProfileNames lists the names attach takes in place of a persisted
// profile's ID, written as the sentence fragment every text that offers them
// repeats: the input's description, the attach usage line, the attach error
// hint and the meta-tool group description in internal/tools.
//
// They are the preset keys of the default profiles GitLab defines
// (Security::DefaultScanProfilesHelper on master, b03c97a8, 2026-10-29): a
// key is the profile's scan type, except for the second business logic
// profile, business_logic_security_review, and the three Triage and Remediation
// presets, which GitLab 19.4 added behind the triage_and_remediation_profile
// flag, on by default. For such a name attach finds or creates the
// namespace's default profile. They are not the SecurityScanProfileType enum:
// container_scanning is a scan type GitLab defines no default profile for,
// and FindOrCreateService answers it by name with "Could not find a default
// scan profile for this type", which the mutation turns into a
// resource-not-available error (see [RefusedByName]). The package's tests
// hold this list to that enum, so a scan type GitLab adds fails them until
// someone decides which side of the line it falls on: business_logic gained
// its default profile in 19.5 (a31b9ef3, "Enable BLSA through a security
// scan profile") and skillguard in 19.6 (f2f4fc16, "Enable SkillGuard through
// a security scan profile"), which the re-pin of 2026-10-29 found. 19.6 also
// built a second business logic profile, keyed business_logic_security_review,
// which no enum value announces. The enum
// spells skillguard SKILL_ANALYZER from 19.8 on, and the key attach takes is
// still the scan type.
//
// It is one literal rather than two joined with a plus, for the reason
// [errDetachIdentifier] gives: a plus at package level is a mutant no test
// can reach.
const DefaultProfileNames = "secret_detection, sast, dependency_scanning, dependency_scanning_post_processing, business_logic, business_logic_security_review, skillguard, triage_and_remediation_conservative, triage_and_remediation_standard, or triage_and_remediation_proactive"

// DefaultProfileFloors says from which GitLab release each name of
// [DefaultProfileNames] exists, in the words every text offering the names
// adds after them, so a caller of an older instance is not handed a name its
// GitLab refuses. secret_detection is as old as scan profiles themselves
// (18.7), which is before the attach itself ([needsMutations]), so it needs no
// word of its own. Read from Security::DefaultScanProfilesHelper at every stable branch
// from 18-7 to 19-5 and on master: sast arrives at 18.10 and
// dependency_scanning at 18.11, both behind a feature flag until 19.0,
// dependency_scanning_post_processing at 19.2, the Triage and Remediation
// presets at 19.4, business_logic at 19.5, and skillguard and
// business_logic_security_review at 19.6.
const DefaultProfileFloors = "sast needs GitLab 18.10 and dependency_scanning needs 18.11, both behind a feature flag until 19.0, dependency_scanning_post_processing needs 19.2, the triage_and_remediation presets need 19.4, business_logic needs 19.5, business_logic_security_review needs 19.6, and skillguard needs 19.6"

// RefusedByName names the SecurityScanProfileType values attach refuses by
// name, in the sentence every text offering [DefaultProfileNames] adds. One
// is the scan type GitLab builds no default profile for; the other is the
// scan type whose default profiles are keyed by preset, so the bare type is
// the key of none of them. FindOrCreateService answers each with "Could not find
// a default scan profile for this type", which the attach mutation replaces
// with a generic resource-not-available error naming none of this, and that
// is why the handler's hint says it.
const RefusedByName = "container_scanning has no default profile, and the bare triage_and_remediation names none of its presets, so attach refuses both by name"

// The operations every error of the attach and of the list opens with.
const (
	attachOperation = "attach security scan profile"
	detachOperation = "detach security scan profile"
	listOperation   = "list project scan profile statuses"
)

// The release each action needs, in the words the error of an older GitLab
// carries and its usage repeats. GitLab 18.7 has the profiles and no way to use one:
// the attach and the detach arrived in 18.9 and the statuses in 19.0.
const (
	needsMutations = "needs GitLab 18.9 or later"
	needsStatuses  = "needs GitLab 19.0 or later"
)

// gidAuthority is the authority every global ID GitLab issues carries, as in
// gid://gitlab/Security::ScanProfile/90. It is what distinguishes a global ID
// from a string that merely starts like one.
const gidAuthority = "gitlab"

// AttachInput holds parameters for attaching a security scan profile to
// projects and/or groups.
type AttachInput struct {
	SecurityScanProfileID string  `json:"security_scan_profile_id" jsonschema:"Security scan profile identifier: the name of a GitLab default profile (secret_detection, sast, dependency_scanning, dependency_scanning_post_processing, business_logic, business_logic_security_review, skillguard, triage_and_remediation_conservative, triage_and_remediation_standard, or triage_and_remediation_proactive), for which attach creates the namespace's default profile on the fly, or the persisted profile's numeric database ID (required by detach). A full gid:// global ID is also accepted. sast needs GitLab 18.10 and dependency_scanning needs 18.11, both behind a feature flag until 19.0, dependency_scanning_post_processing needs 19.2, the triage_and_remediation presets need 19.4, business_logic needs 19.5, business_logic_security_review needs 19.6, and skillguard needs 19.6. container_scanning has no default profile, and the bare triage_and_remediation names none of its presets, so attach refuses both by name,required"`
	ProjectIDs            []int64 `json:"project_ids,omitempty" jsonschema:"Numeric IDs of the projects to attach the profile to"`
	GroupIDs              []int64 `json:"group_ids,omitempty" jsonschema:"Numeric IDs of the groups to attach the profile to"`
	Mode                  string  `json:"mode,omitempty" jsonschema:"What happens to the other profiles of the same scan type on the targets. SET, GitLab's default, attaches to every target and removes its others. REPLACE does the same only on projects that already have one. APPEND keeps the others. FILL_PROFILE_GAPS attaches only to projects with no profile of the scan type, and FILL_SCAN_GAPS only to those with neither a profile nor any scan of that type, which GitLab refuses for a scan type it tracks no coverage of. Needs GitLab 19.6"`
}

// DetachInput holds parameters for detaching a security scan profile from
// projects and/or groups.
type DetachInput struct {
	SecurityScanProfileID string  `json:"security_scan_profile_id" jsonschema:"Persisted scan profile identifier: the profile's numeric database ID (obtained from security_scan_profile.list_project_statuses) or a full gid:// global ID. A scan-type name (dependency_scanning, sast, ...) is not accepted by detach,required"`
	ProjectIDs            []int64 `json:"project_ids,omitempty" jsonschema:"Numeric IDs of the projects to detach the profile from"`
	GroupIDs              []int64 `json:"group_ids,omitempty" jsonschema:"Numeric IDs of the groups to detach the profile from"`
}

// ListProjectStatusesInput holds parameters for listing the scan profile
// statuses of a project.
type ListProjectStatusesInput struct {
	ProjectFullPath string `json:"project_full_path" jsonschema:"Full project path (namespace/project). Numeric project IDs are not accepted by the GraphQL project(fullPath:) field,required"`
}

// MutationOutput confirms a security scan profile attach or detach operation
// and echoes the resolved targets.
type MutationOutput struct {
	toolutil.HintableOutput
	Status                string  `json:"status"`
	Message               string  `json:"message"`
	SecurityScanProfileID string  `json:"security_scan_profile_id"`
	ProjectIDs            []int64 `json:"project_ids,omitempty"`
	GroupIDs              []int64 `json:"group_ids,omitempty"`
}

// ScanProfile represents a security scan profile. The project count is a
// pointer because a release before 19.7 is not asked for it, and zero projects
// is an answer.
type ScanProfile struct {
	ID                string           `json:"id"`
	Name              string           `json:"name"`
	ScanType          string           `json:"scan_type"`
	Description       string           `json:"description,omitempty"`
	GitLabRecommended bool             `json:"gitlab_recommended" jsonschema:"Whether this is one of GitLab's default profiles"`
	Triggers          []string         `json:"triggers,omitempty" jsonschema:"What starts the scan, such as DEFAULT_BRANCH_PIPELINE, MERGE_REQUEST_PIPELINE or GIT_PUSH_EVENT"`
	TriggerSettings   []TriggerSetting `json:"trigger_settings,omitempty" jsonschema:"What each trigger is configured to do, from GitLab 19.7"`
	ProjectCount      *int             `json:"project_count,omitempty" jsonschema:"How many projects the profile is attached to, leaving out archived ones, from GitLab 19.7"`
	CreatedAt         string           `json:"created_at,omitempty"`
	UpdatedAt         string           `json:"updated_at,omitempty"`
}

// TriggerSetting is one trigger of a profile and the settings GitLab runs it
// with.
type TriggerSetting struct {
	TriggerType   string         `json:"trigger_type"`
	Configuration map[string]any `json:"configuration,omitempty" jsonschema:"The settings in effect, under GitLab's own names (excludedPaths, imageSuffix, severityLevel...), leaving out the ones the profile does not set. Which there are depends on the scan type and the trigger"`
}

// ScanProfileStatus represents the status of a scan profile for a project.
type ScanProfileStatus struct {
	Status                  string      `json:"status"`
	ConsecutiveFailureCount int         `json:"consecutive_failure_count" jsonschema:"How many scans have failed in a row"`
	ConsecutiveSuccessCount int         `json:"consecutive_success_count" jsonschema:"How many scans have succeeded in a row"`
	LastScanAt              string      `json:"last_scan_at,omitempty"`
	BuildID                 int64       `json:"build_id,omitempty" jsonschema:"ID of the CI job that last updated the status, which job.get and job.trace take"`
	ScanProfile             ScanProfile `json:"scan_profile"`
}

// ListProjectStatusesOutput contains the scan profile statuses for a project.
type ListProjectStatusesOutput struct {
	toolutil.HintableOutput
	ProjectFullPath string              `json:"project_full_path"`
	Statuses        []ScanProfileStatus `json:"statuses"`
}

// resolveScanProfileGID normalizes a caller-supplied identifier to a GitLab
// GraphQL global ID. A value that is already a global ID is returned verbatim;
// any other value is wrapped with [gl.SecurityScanProfileGID].
func resolveScanProfileGID(identifier string) string {
	identifier = strings.TrimSpace(identifier)
	if strings.HasPrefix(identifier, gidPrefix) {
		return identifier
	}
	return gl.SecurityScanProfileGID(identifier)
}

// validateTargets ensures a scan profile identifier and at least one target
// project or group were supplied.
func validateTargets(profileID string, projectIDs, groupIDs []int64) error {
	if strings.TrimSpace(profileID) == "" {
		return toolutil.ErrFieldRequired("security_scan_profile_id")
	}
	if len(projectIDs) == 0 && len(groupIDs) == 0 {
		return errors.New("provide at least one of project_ids or group_ids")
	}
	return nil
}

// validateDetachIdentifier enforces the detach contract: unlike attach, which
// find-or-creates a profile from a scan-type name, detach operates on an
// already-persisted profile identified by its numeric database ID or a numeric
// gid:// global ID (as returned by list_project_statuses). Rejecting a
// scan-type name here turns an opaque GraphQL mutation failure into an
// actionable validation error before the request is dispatched.
func validateDetachIdentifier(identifier string) error {
	tail := strings.TrimSpace(identifier)
	if rest, ok := strings.CutPrefix(tail, gidPrefix); ok {
		// A global ID is gid://gitlab/<Type>/<id>, and all three parts carry
		// meaning. Reading only the text after the last slash accepted
		// "gid:///5", which has no authority and no type: it passed here and
		// went on the wire unchanged, and GitLab answered a malformed-id error
		// naming nothing the caller could act on. That opaque failure is the
		// one this guard exists to turn into a local one, so the authority and
		// the type are required rather than assumed. The type is not compared
		// against Security::ScanProfile: a global ID for the wrong resource is
		// a different question, and nothing in the detach contract establishes
		// how it should answer.
		authority, typeAndID, found := strings.Cut(rest, "/")
		if !found || authority != gidAuthority {
			return errDetachIdentifier
		}
		// A global ID with no type leaves an empty tail on purpose, so the
		// digit check below is the one place an identifier is refused for
		// being empty. Refusing it here instead would make that check
		// unreachable from this function, and deleting it in turn would make
		// isAllDigits("") answer true, since a loop over no runes finds
		// nothing to object to.
		//
		// The index must be past the start, not merely present: at zero the
		// type is the empty string, which is "gid://gitlab//5". That carries
		// an authority and a separator and still names no resource, so GitLab
		// answers the same malformed-id error as a global ID with no type at
		// all, and it is refused here for the same reason.
		if i := strings.LastIndex(typeAndID, "/"); i > 0 {
			tail = typeAndID[i+1:]
		} else {
			tail = ""
		}
	}
	if !isAllDigits(tail) {
		return errDetachIdentifier
	}
	return nil
}

// errDetachIdentifier is what every rejection in [validateDetachIdentifier]
// answers, so the ways an identifier can be wrong cannot drift into several
// wordings of the same advice.
//
// The message is one literal rather than two joined with a plus. A package
// level declaration carries no coverage counter, so a mutation testing run
// files the arithmetic mutant on that plus as not covered rather than not
// viable, and no test can ever kill it: subtracting one string from another
// does not compile.
var errDetachIdentifier = errors.New("detach requires the persisted profile's numeric ID (from security_scan_profile.list_project_statuses), not a scan-type name")

// isAllDigits reports whether s is non-empty and consists solely of ASCII
// digits.
func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Attach attaches a security scan profile to the given projects and/or groups.
func Attach(ctx context.Context, client *gitlabclient.Client, input AttachInput) (MutationOutput, error) {
	if err := ctx.Err(); err != nil {
		return MutationOutput{}, err
	}
	if err := validateTargets(input.SecurityScanProfileID, input.ProjectIDs, input.GroupIDs); err != nil {
		return MutationOutput{}, err
	}

	hint := "use the name of a GitLab default profile (" + DefaultProfileNames + ") or a persisted profile's numeric ID; " +
		DefaultProfileFloors + "; " + RefusedByName + "; targets must belong to a group namespace " +
		"(not a personal namespace) and share one root namespace; requires Maintainer or Owner on the targets and Ultimate"
	if input.Mode != "" {
		if resp, err := attachWithMode(ctx, client, input); err != nil {
			return MutationOutput{}, mutationRefusal(attachOperation, resp, err,
				"mode needs GitLab 19.6, and an older one refuses it: omit it there; "+hint)
		}
		return attachedOutput(input), nil
	}

	opts := &gl.AttachSecurityScanProfileOptions{
		SecurityScanProfileID: resolveScanProfileGID(input.SecurityScanProfileID),
		ProjectIDs:            input.ProjectIDs,
		GroupIDs:              input.GroupIDs,
	}
	if resp, err := client.GL().SecurityScanProfiles.AttachSecurityScanProfile(opts, gl.WithContext(ctx)); err != nil {
		return MutationOutput{}, mutationRefusal(attachOperation, resp, err, hint)
	}
	return attachedOutput(input), nil
}

// mutationRefusal explains a mutation that attached or detached nothing: a
// request that failed by what failed it, a GitLab without the mutation by the
// release that has it, and any other refusal by hint.
func mutationRefusal(operation string, resp *gl.Response, err error, hint string) error {
	switch {
	case requestFailed(resp):
		return toolutil.WrapErrWithMessage(operation, err)
	case mutationNotServed(err):
		return toolutil.WrapErrWithHint(operation, err, "the action "+needsMutations+", whatever the role and the IDs are")
	default:
		return toolutil.WrapErrWithHint(operation, err, hint)
	}
}

// mutationNotServed reports whether GitLab refused a mutation of this package
// for not having it, or for not having the type of its input. client-go keeps
// GitLab's messages and drops their codes, so the messages are what is read:
// the releases that write them are published already and will not change them.
func mutationNotServed(err error) bool {
	return toolutil.ContainsAny(err, "doesn't exist on type 'Mutation'", "isn't a defined input type")
}

// requestFailed reports whether a mutation got no answer from GitLab's GraphQL
// endpoint, which answers what it refuses, a role or a license among it, with
// HTTP 200. The hint about the profile, the targets and the role explains a
// refusal, so a request that failed goes without it.
func requestFailed(resp *gl.Response) bool {
	return resp == nil || resp.StatusCode != http.StatusOK
}

// attachMutation is client-go's attach mutation, sent by this package only to
// carry a mode, which client-go's options have no field for.
const attachMutation = `
mutation($input: SecurityScanProfileAttachInput!) {
  securityScanProfileAttach(input: $input) {
    errors
  }
}`

// attachWithMode attaches a profile saying what becomes of the others of its
// scan type, returning GitLab's response beside the error as client-go does.
func attachWithMode(ctx context.Context, client *gitlabclient.Client, input AttachInput) (*gl.Response, error) {
	projects := make([]string, 0, len(input.ProjectIDs))
	for _, id := range input.ProjectIDs {
		projects = append(projects, toolutil.FormatGID("Project", id))
	}
	groups := make([]string, 0, len(input.GroupIDs))
	for _, id := range input.GroupIDs {
		groups = append(groups, toolutil.FormatGID("Group", id))
	}
	var answer struct {
		Data struct {
			Attach *struct {
				Errors []string `json:"errors"`
			} `json:"securityScanProfileAttach"`
		} `json:"data"`
		Errors []toolutil.GraphQLError `json:"errors"`
	}
	resp, err := client.GL().GraphQL.Do(gl.GraphQLQuery{
		Query: attachMutation,
		Variables: map[string]any{"input": map[string]any{
			"securityScanProfileId": resolveScanProfileGID(input.SecurityScanProfileID),
			"projectIds":            projects,
			"groupIds":              groups,
			"mode":                  input.Mode,
		}},
	}, &answer, gl.WithContext(ctx))
	if err != nil {
		return resp, err
	}
	if refusal := toolutil.GraphQLTopLevelError(attachOperation, answer.Errors); refusal != nil {
		return resp, refusal
	}
	if answer.Data.Attach == nil {
		return resp, errors.New("GitLab answered without the result of the attach")
	}
	return resp, toolutil.GraphQLMutationError(attachOperation, answer.Data.Attach.Errors)
}

// attachedOutput confirms an attach, echoing its targets.
func attachedOutput(input AttachInput) MutationOutput {
	return MutationOutput{
		Status:                "success",
		Message:               "Successfully attached security scan profile.",
		SecurityScanProfileID: input.SecurityScanProfileID,
		ProjectIDs:            input.ProjectIDs,
		GroupIDs:              input.GroupIDs,
	}
}

// Detach detaches a security scan profile from the given projects and/or groups.
func Detach(ctx context.Context, client *gitlabclient.Client, input DetachInput) (MutationOutput, error) {
	if err := ctx.Err(); err != nil {
		return MutationOutput{}, err
	}
	if err := validateTargets(input.SecurityScanProfileID, input.ProjectIDs, input.GroupIDs); err != nil {
		return MutationOutput{}, err
	}
	if err := validateDetachIdentifier(input.SecurityScanProfileID); err != nil {
		return MutationOutput{}, err
	}

	opts := &gl.DetachSecurityScanProfileOptions{
		SecurityScanProfileID: resolveScanProfileGID(input.SecurityScanProfileID),
		ProjectIDs:            input.ProjectIDs,
		GroupIDs:              input.GroupIDs,
	}
	if resp, err := client.GL().SecurityScanProfiles.DetachSecurityScanProfile(opts, gl.WithContext(ctx)); err != nil {
		return MutationOutput{}, mutationRefusal(detachOperation, resp, err,
			"detach requires the persisted profile's numeric ID (from security_scan_profile.list_project_statuses), not a scan-type name; targets must belong to a group namespace and share one root namespace; requires Maintainer or Owner and Ultimate")
	}
	return MutationOutput{
		Status:                "success",
		Message:               "Successfully detached security scan profile.",
		SecurityScanProfileID: input.SecurityScanProfileID,
		ProjectIDs:            input.ProjectIDs,
		GroupIDs:              input.GroupIDs,
	}, nil
}
