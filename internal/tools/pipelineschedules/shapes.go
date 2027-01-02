// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelineschedules

import (
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// Canonical output shapes mirrored from client-go sub-objects. Per the 1:1
// audit policy (full nested objects) these surface every field of the SDK
// struct on the canonical json keys (owner, last_pipeline, variables, inputs)
// and are replicated here rather than imported from sibling packages to
// preserve the zero-import-cycle constraint (C-IMPORTS).

// OwnerOutput is the owner of a pipeline schedule, which GitLab renders with
// lib/api/entities/user_basic.rb: id, username, public_email, name, state,
// locked, avatar_url and web_url. client-go decodes it into gl.User, whose
// many account fields that entity never sends are not mirrored here.
type OwnerOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url"`
	WebURL      string `json:"web_url"`
}

// ownerOutput converts a gl.User to its output shape, returning nil when the
// SDK value is nil.
func ownerOutput(u *gitlab.User) *OwnerOutput {
	if u == nil {
		return nil
	}
	return &OwnerOutput{
		ID: u.ID, Username: u.Username, PublicEmail: u.PublicEmail, Name: u.Name,
		State: u.State, Locked: u.Locked, AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
}

// LastPipelineOutput is the last pipeline a schedule ran, published whole:
// lib/api/entities/ci/pipeline_schedule_details.rb, which every route that
// answers with one schedule presents, renders it with
// ::API::Entities::Ci::PipelineBasic. gl.LastPipeline decodes the id, sha,
// ref, status and web_url, and the rest of the entity is read from the
// captured answer (ADR-0021, [lastPipelineExtra]). The schedule list presents
// lib/api/entities/ci/pipeline_schedule.rb, which sends no last pipeline.
type LastPipelineOutput struct {
	ID        int64  `json:"id"`
	IID       int64  `json:"iid,omitempty"`
	ProjectID int64  `json:"project_id,omitempty"`
	SHA       string `json:"sha"`
	Ref       string `json:"ref"`
	Status    string `json:"status"`
	Source    string `json:"source,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
	WebURL    string `json:"web_url,omitempty"`
}

// lastPipelineOutput converts a gl.LastPipeline to its output shape, returning
// nil when the SDK value is nil.
func lastPipelineOutput(p *gitlab.LastPipeline) *LastPipelineOutput {
	if p == nil {
		return nil
	}
	return &LastPipelineOutput{
		ID: p.ID, SHA: p.SHA, Ref: p.Ref, Status: p.Status, WebURL: p.WebURL,
	}
}

// scheduleExtra is what a schedule rendered with PipelineScheduleDetails sends
// that gl.PipelineSchedule does not carry: the keys of its last pipeline
// gl.LastPipeline leaves out. Whether there is a last pipeline is read from
// gl.PipelineSchedule, which client-go decodes from the same bytes.
type scheduleExtra struct {
	LastPipeline lastPipelineExtra `json:"last_pipeline"`
}

// lastPipelineExtra is the rest of the PipelineBasic a schedule's last
// pipeline is rendered with. It reads none of the keys gl.LastPipeline
// models, so nothing is read twice.
type lastPipelineExtra struct {
	IID       int64      `json:"iid"`
	ProjectID int64      `json:"project_id"`
	Source    string     `json:"source"`
	CreatedAt *time.Time `json:"created_at"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// capturedScheduleOutput converts a schedule client-go decoded, with the keys
// of its last pipeline the captured answer carried, or reports an answer the
// reader cannot hold, under op.
func capturedScheduleOutput(op string, s *gitlab.PipelineSchedule, captured *gitlabclient.ResponseCapture) (Output, error) {
	var extra scheduleExtra
	if err := captured.Decode(&extra); err != nil {
		return Output{}, toolutil.WrapErr(op, err)
	}
	out := toOutput(s)
	if p, x := out.LastPipeline, extra.LastPipeline; p != nil {
		p.IID = x.IID
		p.ProjectID = x.ProjectID
		p.Source = x.Source
		p.CreatedAt = toolutil.FormatTimePtr(x.CreatedAt)
		p.UpdatedAt = toolutil.FormatTimePtr(x.UpdatedAt)
	}
	return out, nil
}

// VariableObject mirrors gl.PipelineVariable, the variables embedded on a
// pipeline schedule payload.
type VariableObject struct {
	Key          string `json:"key"`
	Value        string `json:"value"`
	VariableType string `json:"variable_type"`
	Raw          bool   `json:"raw"`
}

// variableObjects converts a slice of gl.PipelineVariable, skipping nil
// elements and returning nil for an empty or all-nil slice.
func variableObjects(vars []*gitlab.PipelineVariable) []VariableObject {
	if len(vars) == 0 {
		return nil
	}
	out := make([]VariableObject, 0, len(vars))
	for _, v := range vars {
		if v == nil {
			continue
		}
		out = append(out, VariableObject{
			Key: v.Key, Value: v.Value, VariableType: string(v.VariableType), Raw: v.Raw,
		})
	}
	return out
}

// InputObject mirrors gl.PipelineInput, the pipeline inputs a schedule is
// created or edited with; the response carries them as
// [ScheduleInputOutput]. Its value is secret
// when its name reads as a credential's, as the same input is when a pipeline
// is created or triggered with it.
type InputObject struct {
	Name    string `json:"name"             jsonschema:"Pipeline input name (must match a defined input on the target pipeline)"`
	Value   any    `json:"value,omitempty"  jsonschema:"Pipeline input value. Type depends on the input definition" secret:"by_name"`
	Destroy *bool  `json:"destroy,omitempty" jsonschema:"Set true to delete this input from the schedule (only honored on update)"`
}

// ScheduleInputOutput is a pipeline input as a schedule's response carries
// it: lib/api/entities/ci/pipeline_schedule.rb renders its inputs with
// API::Entities::Ci::Input, which sends a name and a value and nothing else.
// The destroy flag of [InputObject] is a request field GitLab reads on edit
// and never answers with, so the response type leaves it out. The value is
// secret on the same terms as the input's.
type ScheduleInputOutput struct {
	Name  string `json:"name"`
	Value any    `json:"value,omitempty" secret:"by_name"`
}

// inputObjects converts a slice of gl.PipelineInput, skipping nil elements and
// returning nil for an empty or all-nil slice.
func inputObjects(inputs []*gitlab.PipelineInput) []ScheduleInputOutput {
	if len(inputs) == 0 {
		return nil
	}
	out := make([]ScheduleInputOutput, 0, len(inputs))
	for _, in := range inputs {
		if in == nil {
			continue
		}
		out = append(out, ScheduleInputOutput{Name: in.Name, Value: in.Value})
	}
	return out
}

// toPipelineInputs converts the tool-facing InputObject slice to the SDK
// gl.PipelineInput slice for create/edit requests.
func toPipelineInputs(inputs []InputObject) []*gitlab.PipelineInput {
	if len(inputs) == 0 {
		return nil
	}
	out := make([]*gitlab.PipelineInput, 0, len(inputs))
	for _, in := range inputs {
		out = append(out, &gitlab.PipelineInput{
			Name: in.Name, Value: in.Value, Destroy: in.Destroy,
		})
	}
	return out
}
