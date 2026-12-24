// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// widget_inputs.go adds the inputs of an epic's creation and update that
// client-go has no field for to the mutation client-go builds.

package epics

import (
	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// createWidgetOption is the request option that adds the inputs client-go has
// no field for to a creation, nil when the call gives none.
func createWidgetOption(input CreateInput) (gl.RequestOptionFunc, error) {
	params := toolutil.UnmodeledParams{}
	if err := input.AddContentTo(params, input.StartDate != "" || input.DueDate != ""); err != nil {
		return nil, err
	}
	return toolutil.SendWorkItemInput(params), nil
}

// updateWidgetOption is [createWidgetOption] for an update.
func updateWidgetOption(input UpdateInput) (gl.RequestOptionFunc, error) {
	params := toolutil.UnmodeledParams{"confidential": input.Confidential}
	if err := input.AddContentTo(params, input.StartDate != nil || input.DueDate != nil); err != nil {
		return nil, err
	}
	if err := input.AddActivityTo(params); err != nil {
		return nil, err
	}
	return toolutil.SendWorkItemInput(params), nil
}
