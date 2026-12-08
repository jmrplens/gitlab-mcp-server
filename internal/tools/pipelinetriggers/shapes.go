// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package pipelinetriggers

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"
)

// Canonical output shapes mirrored from client-go sub-objects. Per the 1:1
// audit policy (full nested objects) these surface every field of the SDK
// struct on the canonical json keys and are replicated here rather than
// imported from sibling packages to preserve the zero-import-cycle
// constraint (C-IMPORTS).
//
// This file covers the pipeline-trigger sub-objects:
//   - owner   (gl.User, the trigger owner)
//   - user    (gl.BasicUser, the user that started a triggered pipeline)
//   - detailed_status (gl.DetailedStatus on a triggered pipeline)

// UserOutput is the trigger owner, which GitLab renders with
// lib/api/entities/user_basic.rb (lib/api/entities/trigger.rb). client-go
// decodes it into the full gl.User, whose keys beyond UserBasic's (email,
// created_at, bot and the rest) are never on the answer, so the owner
// publishes UserBasic's keys alone.
type UserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// userOutput converts a gl.User to its output shape, returning nil when the
// SDK value is nil.
func userOutput(u *gl.User) *UserOutput {
	if u == nil {
		return nil
	}
	return &UserOutput{
		ID: u.ID, Username: u.Username, PublicEmail: u.PublicEmail, Name: u.Name, State: u.State,
		Locked: u.Locked, AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
}

// BasicUserOutput is the user who started a triggered pipeline, which GitLab
// renders with lib/api/entities/user_basic.rb. public_email and locked are
// the keys gl.BasicUser does not model, read off the captured response by
// [toolutil.FillEmbeddedUsers].
type BasicUserOutput struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	PublicEmail string `json:"public_email,omitempty"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Locked      bool   `json:"locked,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	WebURL      string `json:"web_url,omitempty"`
}

// basicUserOutput converts a gl.BasicUser to its output shape, returning nil
// when the SDK value is nil.
func basicUserOutput(u *gl.BasicUser) *BasicUserOutput {
	if u == nil {
		return nil
	}
	return &BasicUserOutput{
		ID: u.ID, Username: u.Username, Name: u.Name, State: u.State,
		AvatarURL: u.AvatarURL, WebURL: u.WebURL,
	}
}

// DetailedStatusOutput mirrors gl.DetailedStatus, the rich CI status object on
// a triggered pipeline. Documented reference subset per
// doc/api/pipeline_triggers.md ("Trigger a pipeline with a token" response):
// every documented detailed_status field is surfaced, with the nested
// `illustration` object mirrored on its canonical key rather than flattened.
type DetailedStatusOutput struct {
	Icon         string              `json:"icon"`
	Text         string              `json:"text"`
	Label        string              `json:"label"`
	Group        string              `json:"group"`
	Tooltip      string              `json:"tooltip"`
	HasDetails   bool                `json:"has_details"`
	DetailsPath  string              `json:"details_path"`
	Illustration *IllustrationOutput `json:"illustration,omitempty"`
	Favicon      string              `json:"favicon,omitempty"`
}

// IllustrationOutput mirrors gl.DetailedStatusIllustration, the nested
// illustration object of a detailed CI status. Documented as `null` in
// doc/api/pipeline_triggers.md; the SDK surfaces its single image field.
type IllustrationOutput struct {
	Image string `json:"image,omitempty"`
}

// detailedStatusOutput converts a gl.DetailedStatus to its output shape,
// returning nil when the SDK value is nil. The nested illustration object is
// surfaced only when it carries a non-empty image, matching the documented
// `"illustration": null` default.
func detailedStatusOutput(d *gl.DetailedStatus) *DetailedStatusOutput {
	if d == nil {
		return nil
	}
	out := &DetailedStatusOutput{
		Icon: d.Icon, Text: d.Text, Label: d.Label, Group: d.Group,
		Tooltip: d.Tooltip, HasDetails: d.HasDetails, DetailsPath: d.DetailsPath,
		Favicon: d.Favicon,
	}
	if d.Illustration.Image != "" {
		out.Illustration = &IllustrationOutput{Image: d.Illustration.Image}
	}
	return out
}
