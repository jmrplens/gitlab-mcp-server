// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package billingadmin

import (
	"context"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// paramNamespaceID is the parameter every namespace route is named by.
const paramNamespaceID = "namespace_id"

// paramSubscriptionAttributes is the parameter a namespace update nests its
// subscription's settings under.
const paramSubscriptionAttributes = "gitlab_subscription_attributes"

// The hints of a refused namespace billing request. GitLab answers 404 for a
// namespace or a purchase it does not find, and on a Community Edition
// instance for every one of these routes, which only the Enterprise Edition
// codebase mounts; 401 or 403 to a caller who is not an administrator, and a
// plain 403 on a self-managed instance for the storage limit exclusions,
// which GitLab serves on GitLab.com only; 400 or 422 for values it does not
// accept. The card validation, the Community Edition's own route, has its
// refusals in credit_card.go.
const (
	hintBillingNotFound = "GitLab finds no such namespace or purchase. Pass the namespace's ID or full path. These routes are mounted only by GitLab's Enterprise Edition codebase"
	hintBillingRefused  = "the billing routes answer administrators only, and the storage limit exclusions GitLab.com only"
	hintBillingInvalid  = "GitLab refused the values, and the message names the parameter. Dates are YYYY-MM-DD"
)

// send sends one billing request and decodes its answer into out, which is
// nil for an answer with no body.
func send(ctx context.Context, client *gitlabclient.Client, op, method, path string, body, out any) error {
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return toolutil.WrapErr(op, err)
	}
	if _, err = client.GL().Do(req, out); err != nil {
		return refusal(op, err)
	}
	return nil
}

// refusal wraps what GitLab refused a namespace billing request with, adding
// the way out its status names. The administrator hint follows a permission
// refusal rather than a 403, since GitLab refuses a missing permission with
// 401 at a family of REST routes; the storage limit exclusions' plain 403
// passes the same predicate, so the hint still names GitLab.com for them.
func refusal(op string, err error) error {
	switch {
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintBillingNotFound)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest), toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity):
		return toolutil.WrapErrWithHint(op, err, hintBillingInvalid)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintBillingRefused)
	default:
		return toolutil.WrapErrWithMessage(op, err)
	}
}

// requireNamespace refuses, before any request, a call that has ended or
// names no namespace. Each handler escapes the namespace into its own route,
// so the route's literal and its pieces stay readable where it is sent.
func requireNamespace(ctx context.Context, op string, namespace toolutil.StringOrInt) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(namespace.String()) == "" {
		return toolutil.ErrRequiredString(op, paramNamespaceID)
	}
	return nil
}

// dateField is one date input and the value the caller gave it, nil when the
// input was left out.
type dateField struct {
	name  string
	value *string
}

// checkDates refuses, before any request, a date input whose value is not a
// date, naming the input and quoting the value. An input left out or sent
// empty, which an update sends to clear a date, is not judged.
func checkDates(fields ...dateField) error {
	for _, field := range fields {
		if field.value == nil {
			continue
		}
		if _, err := toolutil.ParseDateField(field.name, *field.value); err != nil {
			return err
		}
	}
	return nil
}

// dates are the date inputs of a subscription's settings, each named with
// prefix before it: empty where they are top-level parameters, and
// "gitlab_subscription_attributes." where a namespace update nests them.
func (a SubscriptionAttributes) dates(prefix string) []dateField {
	return []dateField{
		{name: prefix + "end_date", value: a.EndDate},
		{name: prefix + "trial_starts_on", value: a.TrialStartsOn},
		{name: prefix + "trial_ends_on", value: a.TrialEndsOn},
	}
}

// requireStrings refuses, before any request, a required parameter left
// blank, naming the first one.
func requireStrings(op string, fields ...[2]string) error {
	for _, field := range fields {
		if strings.TrimSpace(field[1]) == "" {
			return toolutil.ErrRequiredString(op, field[0])
		}
	}
	return nil
}
