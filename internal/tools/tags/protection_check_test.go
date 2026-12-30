// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// protection_check_test.go holds what tag.protect answers when GitLab stored
// less than was asked, and when the rule was already there.
package tags

import (
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The versions a Community Edition and an Enterprise Edition instance report.
const (
	communityVersion    = `{"version":"19.7.0","enterprise":false}`
	oldCommunityVersion = `{"version":"18.10.8","enterprise":false}`
	enterpriseVersion   = `{"version":"19.7.0-ee","enterprise":true}`
)

// tagRuleGitLab is a stand-in GitLab with one protected tag rule: it answers
// the version, a write of the rule with writeStatus and writeBody, and a read
// of it with readStatus and rule.
type tagRuleGitLab struct {
	version     string
	writeStatus int
	writeBody   string
	readStatus  int
	rule        string
}

// client returns a client of the stand-in that has read its version, and the
// requests it was sent besides that read.
func (g tagRuleGitLab) client(t *testing.T) (*gitlabclient.Client, *testutil.VersionedGitLab) {
	t.Helper()
	gitlab := &testutil.VersionedGitLab{VersionStatus: http.StatusOK, VersionBody: g.version, Next: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			testutil.RespondJSON(w, g.readStatus, g.rule)
			return
		}
		testutil.RespondJSON(w, g.writeStatus, g.writeBody)
	})}
	client := testutil.NewTestClient(t, gitlab)
	if _, answered := client.ReadVersion(t.Context()); !answered {
		t.Fatal("the stand-in did not answer its version")
	}
	return client, gitlab
}

// TestProtectTag_TheAnswerSaysWhatGitLabStored verifies what tag.protect
// answers for each way GitLab takes the call: the rule alone when it holds all
// that was asked, an answer marked as an error with the rule in full when
// GitLab dropped a part, and for a rule that was already there, which GitLab
// refuses with 422 for its taken name, the same comparison saying that nothing
// was changed.
func TestProtectTag_TheAnswerSaysWhatGitLabStored(t *testing.T) {
	const (
		taken       = `{"message":["Name has already been taken"]}`
		maintainers = `{"id":10,"access_level":40,"access_level_description":"Maintainers"}`
		rule        = `{"name":"v*","create_access_levels":[` + maintainers + `]}`
	)
	created := func(version, rule string) tagRuleGitLab {
		return tagRuleGitLab{version: version, writeStatus: http.StatusCreated, writeBody: rule}
	}
	existing := func(status int, body string) tagRuleGitLab {
		return tagRuleGitLab{version: enterpriseVersion, writeStatus: status, writeBody: body, readStatus: http.StatusOK, rule: rule}
	}
	cases := []struct {
		name    string
		gitlab  tagRuleGitLab
		input   ProtectTagInput
		isError bool
		says    []string
		silent  []string
	}{
		{
			name:   "all that was asked is there",
			gitlab: created(enterpriseVersion, rule),
			input:  ProtectTagInput{CreateAccessLevel: new(40)},
			says:   []string{"tag.unprotect"},
			silent: []string{"Already protected", "Not there", "Not confirmed"},
		},
		{
			name:   "a deploy key, which comes back at the Maintainer level",
			gitlab: created(communityVersion, `{"name":"v*","create_access_levels":[{"id":10,"access_level":40,"access_level_description":"ci","deploy_key_id":3}]}`),
			input:  ProtectTagInput{AllowedToCreate: []TagPermission{{DeployKeyID: 3}}},
			silent: []string{"Not there", "Not confirmed"},
		},
		{
			name:    "a user Community Edition dropped",
			gitlab:  created(communityVersion, rule),
			input:   ProtectTagInput{AllowedToCreate: []TagPermission{{UserID: 5}}},
			isError: true,
			says:    []string{"do not repeat", "allowed_to_create user 5", "Community Edition", "tag.get_protected"},
			silent:  []string{"tag.unprotect"},
		},
		{
			name:    "a role Community Edition did not give",
			gitlab:  created(communityVersion, rule),
			input:   ProtectTagInput{CreateAccessLevel: new(0)},
			isError: true,
			says:    []string{"do not repeat", "create_access_level No access", "tag.get_protected"},
			silent:  []string{"Community Edition", "tag.unprotect"},
		},
		{
			name:    "a group an Enterprise Edition dropped",
			gitlab:  created(enterpriseVersion, rule),
			input:   ProtectTagInput{AllowedToCreate: []TagPermission{{GroupID: 9}}},
			isError: true,
			says:    []string{"allowed_to_create group 9"},
			silent:  []string{"Community Edition"},
		},
		{
			name:   "already protected as asked",
			gitlab: existing(http.StatusUnprocessableEntity, taken),
			input:  ProtectTagInput{CreateAccessLevel: new(40)},
			says:   []string{"Already protected", "nothing was changed"},
			silent: []string{"Not there"},
		},
		{
			name:   "already protected, answered as a conflict",
			gitlab: existing(http.StatusConflict, `{"message":"Protected tag already exists"}`),
			says:   []string{"Already protected", "nothing was changed"},
		},
		{
			name:    "already protected with another role",
			gitlab:  existing(http.StatusUnprocessableEntity, taken),
			input:   ProtectTagInput{CreateAccessLevel: new(30)},
			isError: true,
			says:    []string{"nothing was changed", "create_access_level Developer", "tag.get_protected", "ask the user", "without protection"},
		},
		{
			// GitLab dropped nothing here: the rule never held the key, which
			// this instance takes.
			name:    "already protected without the deploy key on Community Edition",
			gitlab:  tagRuleGitLab{version: communityVersion, writeStatus: http.StatusUnprocessableEntity, writeBody: taken, readStatus: http.StatusOK, rule: rule},
			input:   ProtectTagInput{AllowedToCreate: []TagPermission{{DeployKeyID: 3}}},
			isError: true,
			says:    []string{"nothing was changed", "allowed_to_create deploy key 3", "tag.get_protected"},
			silent:  []string{"**Why**", "Community Edition"},
		},
		{
			name:   "a deploy key the token cannot read",
			gitlab: created(enterpriseVersion, `{"name":"v*","create_access_levels":[{"id":10,"access_level":40,"access_level_description":"Deploy key","deploy_key_id":null}]}`),
			input:  ProtectTagInput{AllowedToCreate: []TagPermission{{DeployKeyID: 3}}},
			says:   []string{"Not confirmed", "allowed_to_create deploy key 3", "tag.get_protected"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, _ := tc.gitlab.client(t)
			tc.input.ProjectID, tc.input.TagName = "42", "v*"
			out, err := ProtectTag(t.Context(), client, tc.input)
			if err != nil {
				t.Fatalf("ProtectTag() unexpected error: %v", err)
			}
			if out.Name != "v*" || len(out.CreateAccessLevels) != 1 {
				t.Errorf("the output is %+v, want the rule GitLab holds", out)
			}
			text, isError := renderedTagRule(t, out)
			if isError != tc.isError {
				t.Errorf("the answer is marked as an error = %t, want %t", isError, tc.isError)
			}
			for _, want := range tc.says {
				if !strings.Contains(text, want) {
					t.Errorf("the answer does not say %q:\n%s", want, text)
				}
			}
			for _, unwanted := range tc.silent {
				if strings.Contains(text, unwanted) {
					t.Errorf("the answer says %q:\n%s", unwanted, text)
				}
			}
		})
	}
}

// renderedTagRule returns the one text block a rule is answered with, and
// whether the answer is marked as an error.
func renderedTagRule(t *testing.T, out ProtectedTagOutput) (text string, isError bool) {
	t.Helper()
	result := toolutil.MarkdownForResult(out)
	if result == nil || len(result.Content) != 1 {
		t.Fatalf("the answer renders as %+v, want one block", result)
	}
	block, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("the block is a %T, want text", result.Content[0])
	}
	return block.Text, result.IsError
}

// TestProtectTag_TheExistingRuleCannotBeRead verifies that a rule GitLab says
// is there and then does not answer is reported as the refusal of the write,
// with the action that lists what is protected.
func TestProtectTag_TheExistingRuleCannotBeRead(t *testing.T) {
	client, _ := tagRuleGitLab{
		version: enterpriseVersion, writeStatus: http.StatusUnprocessableEntity, writeBody: `{"message":["Name has already been taken"]}`,
		readStatus: http.StatusForbidden, rule: `{"message":"403 Forbidden"}`,
	}.client(t)
	_, err := ProtectTag(t.Context(), client, ProtectTagInput{ProjectID: "42", TagName: "v*"})
	for _, want := range []string{"has already been taken", "nothing was changed", "tag.list_protected"} {
		t.Run(want, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want it to say %q", err, want)
			}
		})
	}
}

// TestProtectTag_AnotherRefusalIsNotARuleThatIsThere verifies that a 422 about
// anything but the taken name is GitLab's refusal of the call, and that no rule
// is read for it or said to be there.
func TestProtectTag_AnotherRefusalIsNotARuleThatIsThere(t *testing.T) {
	client, gitlab := tagRuleGitLab{
		version: enterpriseVersion, writeStatus: http.StatusUnprocessableEntity, writeBody: `{"message":["Create access levels user is not a member of the project"]}`,
		readStatus: http.StatusOK, rule: `{"name":"v*"}`,
	}.client(t)
	_, err := ProtectTag(t.Context(), client, ProtectTagInput{ProjectID: "42", TagName: "v*", AllowedToCreate: []TagPermission{{UserID: 5}}})
	if err == nil || !strings.Contains(err.Error(), "is not a member of the project") {
		t.Fatalf("error = %v, want GitLab's message", err)
	}
	if strings.Contains(err.Error(), "nothing was changed") {
		t.Errorf("the refusal is explained as a rule that is there: %v", err)
	}
	if gitlab.Sent() != 1 {
		t.Errorf("%d request(s) were sent, want the write alone", gitlab.Sent())
	}
}

// TestProtectTag_AnOlderCommunityEditionDropsTheEntries verifies that no
// request is sent for the entries a Community Edition release does not read,
// which would leave the tag to every Maintainer.
func TestProtectTag_AnOlderCommunityEditionDropsTheEntries(t *testing.T) {
	client, gitlab := tagRuleGitLab{version: oldCommunityVersion, writeStatus: http.StatusCreated, writeBody: `{"name":"v*"}`}.client(t)
	_, err := ProtectTag(t.Context(), client, ProtectTagInput{ProjectID: "42", TagName: "v*", AllowedToCreate: []TagPermission{{DeployKeyID: 3}}})
	for _, want := range []string{"nothing was sent", "allowed_to_create", "18.11", "18.10.8", "create_access_level"} {
		t.Run(want, func(t *testing.T) {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("error = %v, want it to say %q", err, want)
			}
		})
	}
	if gitlab.Sent() != 0 {
		t.Errorf("%d request(s) were sent, want none", gitlab.Sent())
	}
}
