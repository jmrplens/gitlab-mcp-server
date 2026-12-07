// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// increment.go counts a Service Ping event through the two increment routes
// GitLab keeps beside the internal events API (lib/api/usage_data.rb): one
// adds to the event's counter, the other records the caller as a unique user
// of it. client-go models neither, so both requests are built here through
// NewRequest.

package usagedata

import (
	"context"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the two increments.
const (
	incrementCounterPath     = "usage_data/increment_counter"
	incrementUniqueUsersPath = "usage_data/increment_unique_users"
)

// The operations the increments wrap their errors with.
const (
	opIncrementCounter     = "usage_data_increment_counter"
	opIncrementUniqueUsers = "usage_data_increment_unique_users"
)

// The hints of a refused increment. GitLab logs and ignores an event it does
// not know and answers 200 all the same, so a refusal is about the route: 429
// past its rate limit for tracked events, 401 to an anonymous caller, and a
// 404 that names no event.
const (
	hintIncrementNotFound    = "GitLab answered not found for the increment route itself. It counts only the events its definitions declare, which admin.usage_data_metric_definitions lists, and ignores any other without refusing it"
	hintIncrementRateLimited = "GitLab limits how many events a user tracks in a period. Wait before tracking more"
)

// statusAccepted is the status an increment GitLab accepted publishes. It
// says accepted rather than counted: GitLab answers an event it does not know
// with the same 200 and ignores it, so the answer proves the request reached
// the route and nothing about the counter.
const statusAccepted = "accepted"

// IncrementInput names the event to count.
type IncrementInput struct {
	Event string `json:"event" jsonschema:"Name of the event, as GitLab's event definitions declare it, such as i_quickactions_page,required"`
}

// incrementBody is the body both increments send.
type incrementBody struct {
	Event string `json:"event"`
}

// IncrementOutput is GitLab's acceptance of an increment, which answers no
// body of its own.
type IncrementOutput struct {
	toolutil.HintableOutput
	Event  string `json:"event"`
	Status string `json:"status"`
}

// IncrementCounter adds one to the counter of a Service Ping event, through
// POST /usage_data/increment_counter.
func IncrementCounter(ctx context.Context, client *gitlabclient.Client, input IncrementInput) (IncrementOutput, error) {
	return increment(ctx, client, opIncrementCounter, incrementCounterPath, input)
}

// IncrementUniqueUsers records the caller as a unique user of a Service Ping
// event, through POST /usage_data/increment_unique_users.
func IncrementUniqueUsers(ctx context.Context, client *gitlabclient.Client, input IncrementInput) (IncrementOutput, error) {
	return increment(ctx, client, opIncrementUniqueUsers, incrementUniqueUsersPath, input)
}

// increment sends one increment of path and publishes GitLab's acceptance.
func increment(ctx context.Context, client *gitlabclient.Client, op, path string, input IncrementInput) (IncrementOutput, error) {
	if err := ctx.Err(); err != nil {
		return IncrementOutput{}, err
	}
	if strings.TrimSpace(input.Event) == "" {
		return IncrementOutput{}, toolutil.ErrRequiredString(op, "event")
	}
	req, err := client.GL().NewRequest(http.MethodPost, path, incrementBody(input), []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return IncrementOutput{}, toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, nil); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusTooManyRequests) {
			return IncrementOutput{}, toolutil.WrapErrWithHint(op, err, hintIncrementRateLimited)
		}
		return IncrementOutput{}, toolutil.WrapErrWithStatusHint(op, err, http.StatusNotFound, hintIncrementNotFound)
	}
	return IncrementOutput{Event: input.Event, Status: statusAccepted}, nil
}
