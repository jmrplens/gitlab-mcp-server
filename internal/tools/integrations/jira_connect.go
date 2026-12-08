// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package integrations

import (
	"context"
	"net/http"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// jiraConnectSubscriptionsPath subscribes a namespace to a GitLab for Jira
// Cloud installation (lib/api/integrations/jira_connect/subscriptions.rb),
// which client-go does not model.
const jiraConnectSubscriptionsPath = "integrations/jira_connect/subscriptions"

// opJiraConnectSubscribe is the operation the subscription wraps its errors
// with.
const opJiraConnectSubscribe = "jira_connect_subscribe"

// hintJiraConnectSubscribe is what a refused subscription carries.
const hintJiraConnectSubscribe = "the jwt must be the token the GitLab for Jira Cloud app issued for this installation, unexpired and signed with its shared secret, " +
	"and the caller needs the Maintainer role on the namespace; GitLab answers 401 for a token it cannot verify"

// JiraConnectSubscribeInput names the namespace to subscribe and the JWT
// the Jira app issued. The JWT authenticates the installation, so it is a
// credential: the handler sends it to GitLab and never returns it.
type JiraConnectSubscribeInput struct {
	JWT           string `json:"jwt"            jsonschema:"JWT the GitLab for Jira Cloud app issued, signed with the installation's shared secret,required" secret:"true"`
	NamespacePath string `json:"namespace_path" jsonschema:"Full path of the group or user namespace to subscribe, such as my-group,required"`
}

// JiraConnectSubscribeOutput is what GitLab answered the subscription with.
type JiraConnectSubscribeOutput struct {
	toolutil.HintableOutput
	NamespacePath string `json:"namespace_path"`
	Success       bool   `json:"success"`
}

// SubscribeJiraConnect subscribes a namespace to the GitLab for Jira Cloud
// installation the JWT names, through POST
// /integrations/jira_connect/subscriptions.
func SubscribeJiraConnect(ctx context.Context, client *gitlabclient.Client, input JiraConnectSubscribeInput) (JiraConnectSubscribeOutput, error) {
	if err := ctx.Err(); err != nil {
		return JiraConnectSubscribeOutput{}, err
	}
	if strings.TrimSpace(input.JWT) == "" {
		return JiraConnectSubscribeOutput{}, toolutil.ErrRequiredString(opJiraConnectSubscribe, "jwt")
	}
	if strings.TrimSpace(input.NamespacePath) == "" {
		return JiraConnectSubscribeOutput{}, toolutil.ErrRequiredString(opJiraConnectSubscribe, "namespace_path")
	}
	body := struct {
		JWT           string `json:"jwt"`
		NamespacePath string `json:"namespace_path"`
	}{JWT: input.JWT, NamespacePath: input.NamespacePath}
	var answer struct {
		Success bool `json:"success"`
	}
	req, err := client.GL().NewRequest(http.MethodPost, jiraConnectSubscriptionsPath, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err == nil {
		_, err = client.GL().Do(req, &answer)
	}
	if err != nil {
		// IsPermissionRefusal covers GitLab's 401 for a JWT it cannot verify,
		// which carries no RFC 6750 error code. A bare 401 check would also
		// match a refusal of the session's own token (invalid_token), and the
		// hint would then blame the JWT and the role instead.
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) || toolutil.IsPermissionRefusal(err) {
			return JiraConnectSubscribeOutput{}, toolutil.WrapErrWithHint(opJiraConnectSubscribe, err, hintJiraConnectSubscribe)
		}
		return JiraConnectSubscribeOutput{}, toolutil.WrapErrWithMessage(opJiraConnectSubscribe, err)
	}
	return JiraConnectSubscribeOutput{NamespacePath: input.NamespacePath, Success: answer.Success}, nil
}

// FormatJiraConnectSubscribeMarkdown renders the subscription's answer.
func FormatJiraConnectSubscribeMarkdown(out JiraConnectSubscribeOutput) string {
	var b strings.Builder
	c := toolutil.NewCard(&b, "Jira Connect Subscription")
	c.Field("Namespace", out.NamespacePath)
	c.Bool("Subscribed", out.Success)
	c.End(toolutil.HintAction(actionIntegrationList, "read the integrations of one of the namespace's projects"))
	return b.String()
}
