// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// billingSpecs returns the admin actions of licensing and namespace billing
// issue 1950 reaches.
func billingSpecs(_ *gitlabclient.Client) []toolutil.ActionSpec {
	return nil
}

// billingMeta is the discovery metadata of the actions billingSpecs returns,
// keyed by individual tool name as adminActionMeta is.
var billingMeta = map[string]adminActionMetaEntry{}
