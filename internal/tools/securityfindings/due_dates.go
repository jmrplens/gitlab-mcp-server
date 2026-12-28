// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package securityfindings

import (
	"context"
	"fmt"
	"regexp"
	"time"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

const mutationSetDueDates = `
mutation($projectPath: String!, $updates: [FindingDueDatesSetInput!]!) {
  bulkSetVulnerabilityFindingsDueDates(input: {projectFullPath: $projectPath, updates: $updates}) {
    assigned
    removed
    skipped
    errors {
      findingUuid
      code
      message
    }
  }
}
`

// maxDueDateUpdates is the longest list GitLab takes
// (Types::BaseArgument::MAX_ARRAY_SIZE).
const maxDueDateUpdates = 1000

// setDueDatesOperation is how the due dates are reported. GitLab 18.11 has the
// mutation and refuses every caller of it, in the words of a missing
// permission, until an administrator turns its feature flag on
// (authorize! in the service named below); 19.0 has no flag.
var setDueDatesOperation = operation{
	name: "security_finding_remediation_schedule", field: "bulkSetVulnerabilityFindingsDueDates",
	refusal: "setting a due date needs the Maintainer or the Security Manager role in the project, or a custom role with the permission, and GitLab Ultimate; " +
		"check project_path with project.get. On 18.11 it also needs the vulnerability_finding_set_due_dates_api feature flag, which is off until an administrator turns it on",
	older:  "this action needs GitLab 18.11, which added its mutation",
	object: "counts", check: "read a finding's vulnerability with vulnerability.get, naming due_date in include,",
}

// findingUUID is the form GitLab writes a finding's UUID in. It looks one up
// in any spelling and then compares the text, so it reports a finding named in
// another spelling as not found after it has removed its due date
// (ee/app/services/vulnerabilities/findings/finding_due_dates/bulk_set_due_dates_service.rb).
var findingUUID = regexp.MustCompile(findingUUIDPattern)

const findingUUIDPattern = `^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`

// DueDateUpdate sets the due date of one finding or removes it.
type DueDateUpdate struct {
	FindingUUID  string  `json:"finding_uuid" jsonschema:"UUID of the finding as security_finding.list answers it, in lower case. The finding needs a vulnerability,required"`
	DueDate      *string `json:"due_date,omitempty" jsonschema:"Date the finding should be fixed by, as YYYY-MM-DD"`
	ClearDueDate bool    `json:"clear_due_date,omitempty" jsonschema:"Set true to remove the due date instead of setting one"`
}

// SetDueDatesInput is the input for setting the due dates of findings.
type SetDueDatesInput struct {
	ProjectPath string          `json:"project_path" jsonschema:"Full path of the project the findings belong to (e.g. my-group/my-project),required"`
	Updates     []DueDateUpdate `json:"updates" jsonschema:"The findings to change, 1 to 1000 of them and each once. Each names either due_date or clear_due_date,required"`
}

// DueDateError is one finding whose due date GitLab did not change.
type DueDateError struct {
	FindingUUID string `json:"finding_uuid,omitempty"`
	Code        string `json:"code"`
	Message     string `json:"message"`
}

// SetDueDatesOutput counts what GitLab did with the findings it was given. It
// applies what it can, so some may be set while others are not.
type SetDueDatesOutput struct {
	toolutil.HintableOutput
	Assigned int64          `json:"assigned"`
	Removed  int64          `json:"removed"`
	Skipped  int64          `json:"skipped"`
	Errors   []DueDateError `json:"errors,omitempty"`

	// partial is GitLab's account of an answer it gave in part.
	partial string
}

// gqlDueDatesPayload is the payload of the mutation. The counts are pointers
// because the schema lets GitLab answer none.
type gqlDueDatesPayload struct {
	Assigned *int64 `json:"assigned"`
	Removed  *int64 `json:"removed"`
	Skipped  *int64 `json:"skipped"`
	Errors   []struct {
		FindingUUID string `json:"findingUuid"`
		Code        string `json:"code"`
		Message     string `json:"message"`
	} `json:"errors"`
}

// dueDateVariable reads one update into the object GitLab's list takes. GitLab
// removes the date of an update that names none, so one that says neither is
// refused rather than read as a removal.
func dueDateVariable(update DueDateUpdate) (map[string]any, error) {
	if !findingUUID.MatchString(update.FindingUUID) {
		return nil, fmt.Errorf("finding_uuid %q is not a UUID as security_finding.list answers one, in lower case with its dashes", update.FindingUUID)
	}
	if update.ClearDueDate {
		if update.DueDate != nil {
			return nil, fmt.Errorf("finding %s names both due_date and clear_due_date, and takes one", update.FindingUUID)
		}
		return map[string]any{"findingUuid": update.FindingUUID, "dueDate": nil}, nil
	}
	if update.DueDate == nil {
		return nil, fmt.Errorf("finding %s names neither due_date nor clear_due_date: true, and takes one", update.FindingUUID)
	}
	if _, err := time.Parse(time.DateOnly, *update.DueDate); err != nil {
		return nil, fmt.Errorf("finding %s: due_date %q is not a date as YYYY-MM-DD; clear_due_date: true removes one", update.FindingUUID, *update.DueDate)
	}
	return map[string]any{"findingUuid": update.FindingUUID, "dueDate": *update.DueDate}, nil
}

// dueDateVariables reads the updates, and refuses a finding named twice: of
// its two dates GitLab keeps the last and says nothing of the other.
func dueDateVariables(updates []DueDateUpdate) ([]map[string]any, error) {
	if len(updates) == 0 || len(updates) > maxDueDateUpdates {
		return nil, fmt.Errorf("updates takes between 1 and %d findings, and got %d", maxDueDateUpdates, len(updates))
	}
	out := make([]map[string]any, 0, len(updates))
	named := make(map[string]int, len(updates))
	for i, update := range updates {
		variable, err := dueDateVariable(update)
		if err != nil {
			return nil, fmt.Errorf("updates[%d]: %w", i, err)
		}
		if first, repeated := named[update.FindingUUID]; repeated {
			return nil, fmt.Errorf("updates[%d]: finding %s is named by updates[%d] already", i, update.FindingUUID, first)
		}
		named[update.FindingUUID] = i
		out = append(out, variable)
	}
	return out, nil
}

// SetDueDates sets or removes the due dates of findings. GitLab changes those
// it can and names the others, which the output carries rather than an error,
// since the rest was done.
func SetDueDates(ctx context.Context, client *gitlabclient.Client, input SetDueDatesInput) (SetDueDatesOutput, error) {
	if input.ProjectPath == "" {
		return SetDueDatesOutput{}, toolutil.ErrRequiredString(setDueDatesOperation.name, "project_path")
	}
	updates, err := dueDateVariables(input.Updates)
	if err != nil {
		return SetDueDatesOutput{}, fmt.Errorf("%s: %w", setDueDatesOperation.name, err)
	}
	payload, partial, err := runMutation(ctx, client, setDueDatesOperation, mutationSetDueDates,
		map[string]any{"projectPath": input.ProjectPath, "updates": updates},
		func(p *gqlDueDatesPayload) (held bool, refusals []string) {
			return p.Assigned != nil && p.Removed != nil && p.Skipped != nil, nil
		})
	if err != nil {
		return SetDueDatesOutput{}, err
	}
	out := SetDueDatesOutput{Assigned: *payload.Assigned, Removed: *payload.Removed, Skipped: *payload.Skipped, partial: partial}
	for _, e := range payload.Errors {
		out.Errors = append(out.Errors, DueDateError{FindingUUID: e.FindingUUID, Code: e.Code, Message: e.Message})
	}
	return out, nil
}
