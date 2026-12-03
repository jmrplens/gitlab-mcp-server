// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package virtualregistry

import (
	"context"
	"errors"
	"net/http"

	gl "gitlab.com/gitlab-org/api/client-go/v3"

	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// The hints a refusal of a virtual registry route carries.
//
// GitLab answers 404 for every switch the feature depends on before it looks
// at the object (ee/lib/api/concerns/virtual_registries): the dependency
// proxy, the Premium license, the group's virtual registry setting, and
// membership of the group, as well as for an object it does not find. It
// answers 401 while the kind's feature flag is off for the group, which is
// why a permission hint names the flag beside the role.
const (
	hintNotFound = "GitLab answers 404 when the registry, upstream or cache entry does not exist, when the caller is not a member of its group, " +
		"and while the feature is unavailable to the group: it needs a Premium license, the dependency proxy enabled on the instance, " +
		"the group's virtual registry setting on, and a top-level group. Check those, then list the group's registries or upstreams for the ID"
	hintRefused = "GitLab answers 401 while the kind's feature flag (container_virtual_registries, maven_virtual_registry, or npm_virtual_registry, " +
		"which is off by default) is off for the group, and 403 to a caller without the role: any member but a Planner pulls and reads, " +
		"and configuring a registry, an upstream or a cache needs the Maintainer or Owner role of the top-level group"
	hintInvalid = "GitLab refused the request: virtual registries live on top-level groups only, a name must be unique among the group's " +
		"registries or upstreams of the kind, a URL must be an http or https address GitLab may reach, username and password go together, " +
		"and a position is between 1 and 20"
)

// Messages of the refusals the handlers make before anything is sent.
const (
	errUpdateNamesNothing = "provide at least one field to change"
	errUsernamePassword   = "username and password go together: send both or neither"
)

// errUpdateNothing is what an update naming no field is refused with,
// beside the fields it may change.
func errUpdateNothing(op, fields string) error {
	return errors.New(op + ": " + errUpdateNamesNothing + " (" + fields + ")")
}

// GroupInput names the top-level group whose virtual registries an action
// reads or creates.
type GroupInput struct {
	GroupID toolutil.StringOrInt `json:"group_id" jsonschema:"Top-level group ID or URL-encoded full path,required"`
}

// RegistryInput names one virtual registry.
type RegistryInput struct {
	RegistryID int64 `json:"registry_id" jsonschema:"Virtual registry ID,required"`
}

// UpstreamInput names one upstream.
type UpstreamInput struct {
	UpstreamID int64 `json:"upstream_id" jsonschema:"Upstream ID,required"`
}

// RegistryUpstreamInput names the link that places an upstream in a
// registry, which GitLab calls a registry upstream.
type RegistryUpstreamInput struct {
	RegistryUpstreamID int64 `json:"registry_upstream_id" jsonschema:"Registry upstream ID: the id of the link between a registry and an upstream, as a registry's registry_upstreams list it,required"`
}

// CacheEntryInput names one cache entry by the identifier GitLab gives it.
type CacheEntryInput struct {
	CacheEntryID string `json:"cache_entry_id" jsonschema:"Cache entry ID as the cache entry listing returns it: a base64 string GitLab derives from the upstream and the entry,required"`
}

// UpstreamLink is the place an upstream holds in a registry, as
// API::Entities::VirtualRegistries::Container::RegistryUpstream and its npm
// twin render it. GitLab leaves out the registry_id when the link is read
// through its registry and the upstream_id when it is read through its
// upstream.
type UpstreamLink struct {
	ID         int64 `json:"id"`
	Position   int64 `json:"position"`
	RegistryID int64 `json:"registry_id,omitempty"`
	UpstreamID int64 `json:"upstream_id,omitempty"`
}

// MavenUpstreamLink is the place a Maven upstream holds in a registry, which
// names a local upstream instead of a remote one when the upstream is local.
type MavenUpstreamLink struct {
	ID              int64  `json:"id"`
	Position        int64  `json:"position"`
	RegistryID      int64  `json:"registry_id,omitempty"`
	UpstreamID      int64  `json:"upstream_id,omitempty"`
	LocalUpstreamID *int64 `json:"local_upstream_id,omitempty"`
}

// UpstreamTestOutput is GitLab's verdict on an upstream's connection: a
// success when the upstream answered a HEAD of a test path with 2xx or 404,
// and otherwise the status or the network error it answered with.
type UpstreamTestOutput struct {
	toolutil.HintableOutput
	Success bool   `json:"success"`
	Result  string `json:"result,omitempty"`
}

// send builds the request a route takes and sends it with the caller's
// context, decoding the answer into out when out is not nil. client-go has
// no method for any virtual registry route, so every action sends through
// here.
func send(ctx context.Context, client *gitlabclient.Client, method, path string, body, out any) (*gl.Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	req, err := client.GL().NewRequest(method, path, body, []gl.RequestOptionFunc{gl.WithContext(ctx)})
	if err != nil {
		return nil, err
	}
	return client.GL().Do(req, out)
}

// refusal names what the caller can do about a refused request: a 404 lists
// the switches the feature depends on beside an unknown object, a permission
// refusal the feature flag and the role, and a 400 the documented limits.
// Any other error keeps GitLab's own words, a read's classified.
func refusal(op string, err error, write bool) error {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case toolutil.IsHTTPStatus(err, http.StatusNotFound):
		return toolutil.WrapErrWithHint(op, err, hintNotFound)
	case toolutil.IsPermissionRefusal(err):
		return toolutil.WrapErrWithHint(op, err, hintRefused)
	case toolutil.IsHTTPStatus(err, http.StatusBadRequest):
		return toolutil.WrapErrWithHint(op, err, hintInvalid)
	case write:
		return toolutil.WrapErrWithMessage(op, err)
	default:
		return toolutil.WrapErr(op, err)
	}
}

// read sends a GET of path and decodes the answer into out.
func read(ctx context.Context, client *gitlabclient.Client, op, path string, query, out any) (*gl.Response, error) {
	resp, err := send(ctx, client, http.MethodGet, path, query, out)
	if err != nil {
		return nil, refusal(op, err, false)
	}
	return resp, nil
}

// write sends a request that changes something, decoding the answer into out
// when out is not nil.
func write(ctx context.Context, client *gitlabclient.Client, op, method, path string, body, out any) error {
	if _, err := send(ctx, client, method, path, body, out); err != nil {
		return refusal(op, err, true)
	}
	return nil
}

// groupScope spells a group's ID or path as the one path segment it is.
func groupScope(group toolutil.StringOrInt) string {
	return gl.PathEscape(string(group))
}

// checkGroup refuses a call that names no group.
func checkGroup(op string, group toolutil.StringOrInt) error {
	if group == "" {
		return toolutil.WrapErrWithMessage(op, toolutil.ErrFieldRequired("group_id"))
	}
	return nil
}

// checkID refuses a call whose ID field is not a positive number.
func checkID(op, field string, id int64) error {
	if id <= 0 {
		return toolutil.ErrRequiredInt64(op, field)
	}
	return nil
}

// checkCredentials refuses a username without a password or the reverse,
// which GitLab refuses with 400 (all_or_none_of).
func checkCredentials(op, username, password string) error {
	if (username == "") != (password == "") {
		return errors.New(op + ": " + errUsernamePassword)
	}
	return nil
}

// credentialsBody is the URL and the credentials a connection test sends,
// each only when set.
type credentialsBody struct {
	URL      string `json:"url,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}
