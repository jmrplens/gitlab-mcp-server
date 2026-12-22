// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package toolutil

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// BoardUserOutput is the board assignee object shared by the project boards
// and group boards APIs, which GitLab renders with
// lib/api/entities/user_basic.rb. gl.BasicUser's created_at is not part of
// that entity, and the public_email and locked it does send are keys
// gl.BasicUser does not model, read off the captured response by
// [FillEmbeddedUsers].
type BoardUserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url"`
	WebURL      string `json:"web_url"`
}

// NewBoardUserOutput converts a gl.BasicUser into the documented board
// assignee subset, returning nil when the SDK value is nil.
func NewBoardUserOutput(u *gl.BasicUser) *BoardUserOutput {
	if u == nil {
		return nil
	}
	return &BoardUserOutput{
		ID: u.ID, Username: u.Username, Name: u.Name, State: u.State,
		AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
}

// BoardListAssigneeOutput is the compact assignee object on a board list
// (Premium/Ultimate assignee list type), which GitLab renders with
// lib/api/entities/user_safe.rb: id, name and username, which
// gl.BoardListAssignee models, and public_email, which it does not and
// [FillEmbeddedUsers] reads off the captured response.
type BoardListAssigneeOutput struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
}

// NewBoardListAssigneeOutput converts a gl.BoardListAssignee into the shared
// output shape, returning nil when the SDK value is nil.
func NewBoardListAssigneeOutput(a *gl.BoardListAssignee) *BoardListAssigneeOutput {
	if a == nil {
		return nil
	}
	return &BoardListAssigneeOutput{ID: a.ID, Name: a.Name, Username: a.Username}
}

// WorkItemStatusOutput is a work item status as
// ee/lib/api/entities/work_items/status.rb renders it. Every key is exposed
// with expose_nil, so a null description, which a default status always has,
// is an empty string here.
type WorkItemStatusOutput struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	IconName    string `json:"icon_name"`
	Color       string `json:"color"`
	Position    int64  `json:"position"`
	Description string `json:"description,omitempty"`
	Category    string `json:"category"`
}

// NewBoardListStatusOutput converts a gl.BoardListStatus, the status GitLab
// sends on a status list and on no other, returning nil when the SDK value is
// nil.
func NewBoardListStatusOutput(s *gl.BoardListStatus) *WorkItemStatusOutput {
	if s == nil {
		return nil
	}
	return &WorkItemStatusOutput{
		ID: s.ID, Name: s.Name, IconName: s.IconName, Color: s.Color,
		Position: s.Position, Description: s.Description, Category: s.Category,
	}
}

// BoardLabelOutput is a board list's `label` as GitLab sends it, the
// LabelBasic entity of lib/api/entities/label_basic.rb. The board pages print
// only its name, color and description, but the entity exposes the label's
// id, text_color and archived flag on every list as well (issue 2021). Its
// description_html is a key gl.Label does not model, read off the captured
// response by [FillEmbeddedLabels].
type BoardLabelOutput struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Color           string `json:"color"`
	TextColor       string `json:"text_color"`
	Description     string `json:"description"`
	DescriptionHTML string `json:"description_html,omitempty"`
	Archived        bool   `json:"archived"`
}

// NewBoardLabelOutput converts a gl.Label into a board list's label,
// returning nil when the SDK value is nil.
func NewBoardLabelOutput(l *gl.Label) *BoardLabelOutput {
	if l == nil {
		return nil
	}
	return &BoardLabelOutput{
		ID: l.ID, Name: l.Name, Color: l.Color, TextColor: l.TextColor,
		Description: l.Description, Archived: l.Archived,
	}
}

// BoardLabelDetailsOutput is a board's `labels[]` entry, which
// lib/api/entities/board.rb renders with LabelBasic, the entity a list's
// label takes: every key of it. client-go decodes a project board's labels
// into LabelDetails, which carries no archived flag, and a group board's into
// Label, which carries no description_html, so the key each leaves out is read
// off the captured response by [FillEmbeddedLabels].
type BoardLabelDetailsOutput struct {
	ID              int64  `json:"id"`
	Name            string `json:"name"`
	Color           string `json:"color"`
	TextColor       string `json:"text_color"`
	Description     string `json:"description"`
	DescriptionHTML string `json:"description_html,omitempty"`
	Archived        bool   `json:"archived"`
}

// NewBoardLabelDetailsOutputs converts a slice of gl.LabelDetails into the
// documented board label subset, skipping nil elements and returning nil
// when no labels remain (consistent with NewCustomAttributeOutputs, so
// callers never serialize an empty array for an effectively-empty input).
func NewBoardLabelDetailsOutputs(details []*gl.LabelDetails) []*BoardLabelDetailsOutput {
	if len(details) == 0 {
		return nil
	}
	out := make([]*BoardLabelDetailsOutput, 0, len(details))
	for _, d := range details {
		if d == nil {
			continue
		}
		out = append(out, &BoardLabelDetailsOutput{
			ID: d.ID, Name: d.Name, Color: d.Color, TextColor: d.TextColor,
			Description: d.Description, DescriptionHTML: d.DescriptionHTML,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// NewIterationOutputFromProjectIteration converts a gl.ProjectIteration
// pointer (the type surfaced on board lists) into the canonical iteration
// object. gl.ProjectIteration has the same field layout as gl.Iteration but
// with a separate type identity for documentation.
func NewIterationOutputFromProjectIteration(it *gl.ProjectIteration) *IterationOutput {
	if it == nil {
		return nil
	}
	return NewIterationOutput((*gl.Iteration)(it))
}
