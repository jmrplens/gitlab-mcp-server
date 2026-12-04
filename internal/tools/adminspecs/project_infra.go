// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// projectInfraSpecs returns the admin actions of a project's infrastructure
// issue 1954 reached.
func projectInfraSpecs(_ *gitlabclient.Client) []toolutil.ActionSpec {
	return nil
}

// projectInfraMeta is the discovery metadata of the actions projectInfraSpecs
// returns, keyed by individual tool name as adminActionMeta is.
var projectInfraMeta = map[string]adminActionMetaEntry{}
