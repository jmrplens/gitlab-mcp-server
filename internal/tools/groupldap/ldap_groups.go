// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package groupldap

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The routes of the instance's LDAP groups (ee/lib/api/ldap.rb): the first
// configured server's, which is the only provider GET /ldap/groups searches,
// and one named provider's, with the provider name in its segment. Both
// match the search as a prefix of the common name and answer at most 20
// groups. client-go models neither, so each request is built here.
const (
	ldapGroupsPath         = "ldap/groups"
	ldapProviderGroupsPath = "ldap/%s/groups"
)

// The operations the three actions report under.
const (
	opDeleteLinkByCN       = "delete group LDAP link by cn"
	opListLDAPGroups       = "list LDAP groups"
	opListLDAPGroupsByProv = "list LDAP groups for provider"
)

// The hints a refusal of the three actions carries. The two listings read
// the directory itself, which GitLab lets an administrator do, and any
// signed-in user while the instance lets group owners manage LDAP settings
// (authenticated_with_ldap_admin_access! in ee/lib/ee/api/helpers.rb). With
// no LDAP server configured, or a provider name the instance does not know,
// GitLab raises inside the route and answers 500 rather than a refusal, and
// a 404 is the catch-all of an instance that does not mount the routes. The
// delete by common name takes the name the link was created with.
const (
	ldapGroupsHint        = "listing LDAP groups requires administrator access, or any signed-in user while the instance setting allow_group_owners_to_manage_ldap is on, and an LDAP server configured on the GitLab instance (the ldap_servers setting of its configuration); the provider is the name the instance gives that server, such as ldapmain; requires Premium/Ultimate"
	ldapLinkByCNHint      = "verify group_id with group.get and pass the cn exactly as group.ldap_link_list lists it; a link created with a filter has no cn and is deleted with group.ldap_link_delete; requires Premium/Ultimate and Owner access"
	paramLDAPCN           = "cn"
	paramLDAPGroupID      = "group_id"
	paramLDAPProvider     = "provider"
	ldapGroupsServerError = "GitLab fails with 500 when the instance configures no LDAP server, or no provider of that name"
	ldapGroupsNotServed   = "this GitLab does not serve the LDAP API, which is Enterprise Edition code"
)

// DeleteByCNInput names the group LDAP link to delete by its common name
// alone.
type DeleteByCNInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Group ID or URL-encoded path,required"`
	CN      string               `json:"cn"       jsonschema:"LDAP Common Name of the link to delete, as group.ldap_link_list lists it,required"`
}

// DeleteByCN deletes a group LDAP link named by its common name, through
// DELETE /groups/:id/ldap_group_links/:cn. GitLab deletes the link of that
// common name whatever its provider.
func DeleteByCN(ctx context.Context, client *gitlabclient.Client, input DeleteByCNInput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if input.GroupID == "" {
		return toolutil.ErrRequiredString(opDeleteLinkByCN, paramLDAPGroupID)
	}
	if strings.TrimSpace(input.CN) == "" {
		return toolutil.ErrRequiredString(opDeleteLinkByCN, paramLDAPCN)
	}
	if _, err := client.GL().Groups.DeleteGroupLDAPLink(string(input.GroupID), input.CN, gl.WithContext(ctx)); err != nil {
		return toolutil.WrapErrWithHint(opDeleteLinkByCN, err, ldapLinkByCNHint)
	}
	return nil
}

// LDAPGroupsInput filters the LDAP groups of the first configured provider.
type LDAPGroupsInput struct {
	Search string `json:"search,omitempty" jsonschema:"Return only the LDAP groups whose common name starts with this text"`
}

// LDAPGroupsForProviderInput names a provider and filters its LDAP groups.
type LDAPGroupsForProviderInput struct {
	Provider string `json:"provider"         jsonschema:"LDAP provider name the instance configures, such as ldapmain,required"`
	Search   string `json:"search,omitempty" jsonschema:"Return only the LDAP groups whose common name starts with this text"`
}

// ldapGroupsQuery is the query both listings send.
type ldapGroupsQuery struct {
	Search string `url:"search,omitempty"`
}

// LDAPGroupOutput is one group of the directory, as API::Entities::LdapGroup
// renders it: its common name, which a group LDAP link names.
type LDAPGroupOutput struct {
	CN string `json:"cn"`
}

// LDAPGroupsOutput holds the LDAP groups a listing found.
type LDAPGroupsOutput struct {
	toolutil.HintableOutput
	// Provider is the provider the listing named, empty for the listing of
	// the first configured provider.
	Provider string            `json:"provider,omitempty"`
	Groups   []LDAPGroupOutput `json:"groups"`
}

// ListLDAPGroups lists up to 20 LDAP groups of the first provider the
// instance configures, the only one GET /ldap/groups searches.
func ListLDAPGroups(ctx context.Context, client *gitlabclient.Client, input LDAPGroupsInput) (LDAPGroupsOutput, error) {
	if err := ctx.Err(); err != nil {
		return LDAPGroupsOutput{}, err
	}
	return listLDAPGroups(ctx, client, opListLDAPGroups, ldapGroupsPath, input.Search, "")
}

// ListLDAPGroupsForProvider lists up to 20 LDAP groups of one provider,
// through GET /ldap/:provider/groups.
func ListLDAPGroupsForProvider(ctx context.Context, client *gitlabclient.Client, input LDAPGroupsForProviderInput) (LDAPGroupsOutput, error) {
	if err := ctx.Err(); err != nil {
		return LDAPGroupsOutput{}, err
	}
	if strings.TrimSpace(input.Provider) == "" {
		return LDAPGroupsOutput{}, toolutil.ErrRequiredString(opListLDAPGroupsByProv, paramLDAPProvider)
	}
	if err := toolutil.RejectTraversalArg(opListLDAPGroupsByProv, paramLDAPProvider, input.Provider); err != nil {
		return LDAPGroupsOutput{}, err
	}
	path := fmt.Sprintf(ldapProviderGroupsPath, url.PathEscape(input.Provider))
	return listLDAPGroups(ctx, client, opListLDAPGroupsByProv, path, input.Search, input.Provider)
}

// listLDAPGroups sends one listing and decodes the groups it answers.
func listLDAPGroups(ctx context.Context, client *gitlabclient.Client, op, path, search, provider string) (LDAPGroupsOutput, error) {
	req, err := client.GL().NewRequest(http.MethodGet, path, &ldapGroupsQuery{Search: search}, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return LDAPGroupsOutput{}, toolutil.WrapErr(op, err)
	}
	var groups []LDAPGroupOutput
	if _, err = client.GL().Do(req, &groups); err != nil {
		if toolutil.IsHTTPStatus(err, http.StatusInternalServerError) {
			return LDAPGroupsOutput{}, toolutil.WrapErrWithHint(op, err, ldapGroupsServerError+"; "+ldapGroupsHint)
		}
		if toolutil.IsHTTPStatus(err, http.StatusNotFound) {
			return LDAPGroupsOutput{}, toolutil.WrapErrWithHint(op, err, ldapGroupsNotServed+"; "+ldapGroupsHint)
		}
		return LDAPGroupsOutput{}, toolutil.WrapErrWithHint(op, err, ldapGroupsHint)
	}
	if groups == nil {
		groups = []LDAPGroupOutput{}
	}
	return LDAPGroupsOutput{Provider: provider, Groups: groups}, nil
}
