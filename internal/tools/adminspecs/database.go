// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package adminspecs

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// databaseSpecs returns the admin actions of database and background
// maintenance issue 1948 reached.
func databaseSpecs(_ *gitlabclient.Client) []toolutil.ActionSpec {
	return nil
}

// databaseMeta is the discovery metadata of the actions databaseSpecs
// returns, keyed by individual tool name as adminActionMeta is.
var databaseMeta = map[string]adminActionMetaEntry{}
