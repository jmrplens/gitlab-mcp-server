// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package tags

import (
	"context"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The params of a protected tag rule, as the comparison of the rule with a call
// names them.
const (
	paramCreateLevel     = "create_access_level"
	paramAllowedToCreate = "allowed_to_create"
)

// protectInstead says what tag.protect takes where the instance does not serve
// an entry of its list: a call that names nobody lets Maintainers create the
// tag.
var protectInstead = map[string]string{paramAllowedToCreate: toolutil.ProtectedRefLevelInstead("create the tag", paramCreateLevel)}

// tagAlreadyProtected is how GitLab refuses to protect a name it has a rule
// for. The route answers the validation's 422 and no 409, which it has for
// branches alone.
const tagAlreadyProtected = "Name has already been taken"

// createAccess returns the one access list of a protected tag beside what the
// call asked of it.
func (input ProtectTagInput) createAccess(out ProtectedTagOutput) toolutil.ProtectedRefAccess {
	entries := make([]toolutil.ProtectedRefEntry, 0, len(input.AllowedToCreate))
	for _, p := range input.AllowedToCreate {
		entries = append(entries, toolutil.ProtectedRefEntry{
			UserID: grantee(p.UserID), GroupID: grantee(p.GroupID), DeployKeyID: grantee(p.DeployKeyID), AccessLevel: p.AccessLevel,
		})
	}
	rows := make([]toolutil.ProtectedRefRow, 0, len(out.CreateAccessLevels))
	for _, al := range out.CreateAccessLevels {
		rows = append(rows, toolutil.ProtectedRefRow{
			ID: al.ID, UserID: al.UserID, GroupID: al.GroupID, DeployKeyID: al.DeployKeyID,
			AccessLevel: al.AccessLevel, Description: al.AccessLevelDescription,
		})
	}
	return toolutil.ProtectedRefAccess{Param: paramAllowedToCreate, LevelParam: paramCreateLevel, Level: input.CreateAccessLevel, Entries: entries, Rows: rows}
}

// grantee returns the ID an entry names, and nothing for the 0 of one it left
// out.
func grantee(id int64) *int64 {
	if id <= 0 {
		return nil
	}
	return &id
}

// compare returns out with what the comparison of the rule with the call
// found.
func (input ProtectTagInput) compare(client *gitlabclient.Client, write toolutil.ProtectedRefWrite, out ProtectedTagOutput) ProtectedTagOutput {
	report := toolutil.CompareProtectedRef(write, []toolutil.ProtectedRefAccess{input.createAccess(out)})
	if report.Contradicted() {
		report.NextStep = toolutil.HintAction(actionTagGetProtected, "read the rule again, and ask the user how to go on. The protection stays as it is meanwhile")
		if write == toolutil.ProtectedRefExisting {
			report.NextStep = toolutil.HintAction(actionTagGetProtected, "read the rule, and ask the user before changing it: GitLab changes no protected tag in place, so another rule means removing this one and protecting the name again, and matching tags are without protection in between")
		} else if report.Missed(paramAllowedToCreate) && client.Build() == edition.BuildCommunity {
			report.Reason = "This GitLab is Community Edition, which takes only deploy keys in " + paramAllowedToCreate + ", from 18.11"
		}
	}
	out.report = report
	return out
}

// isTagAlreadyProtected reports whether GitLab refused to protect a name
// because it has a rule for it.
func isTagAlreadyProtected(err error) bool {
	return toolutil.IsHTTPStatus(err, http.StatusConflict) ||
		toolutil.IsHTTPStatus(err, http.StatusUnprocessableEntity) && toolutil.ContainsAny(err, tagAlreadyProtected)
}

// protectedTagAlreadyExists answers a call for a name that has a rule, by
// reading that rule and comparing it with what was asked. protectErr is
// GitLab's refusal, reported when the rule cannot be read.
func protectedTagAlreadyExists(ctx context.Context, client *gitlabclient.Client, input ProtectTagInput, protectErr error) (ProtectedTagOutput, error) {
	existing, _, err := client.GL().ProtectedTags.GetProtectedTag(string(input.ProjectID), input.TagName, gl.WithContext(ctx))
	if err != nil {
		return ProtectedTagOutput{}, toolutil.WrapErrWithHint("tagProtect", protectErr,
			"a protected tag rule for this name is already there and nothing was changed, but the rule could not be read. Use tag.list_protected to see it")
	}
	return input.compare(client, toolutil.ProtectedRefExisting, protectedTagOutputFromGL(existing)), nil
}
