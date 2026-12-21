// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitlab

import (
	"net/http"
	"net/url"
)

// splitBaseLogin takes the login out of a base URL that carries one
// (https://user:password@gitlab.example.com, the login of a proxy in front of
// the instance) and returns the URL without it. A URL that carries none, or
// that does not parse, comes back as it was written with a nil login.
//
// A URL is printed wherever an address is worth naming: the startup log,
// net/http's errors, which mask the password and not the user name, and the
// links a tool builds from the client's base URL. Holding the URL without its
// login is what keeps every one of them from printing it.
func splitBaseLogin(raw string) (bare string, login *url.Userinfo) {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw, nil
	}
	login = u.User
	u.User = nil
	return u.String(), login
}

// withBaseLogin sends login as HTTP basic authentication on the requests base
// carries to the instance at bare, as net/http does for a URL that holds it.
// base is returned as it is when there is no login to send.
func withBaseLogin(base http.RoundTripper, bare string, login *url.Userinfo) http.RoundTripper {
	if login == nil {
		return base
	}
	instance, err := url.Parse(bare)
	if err != nil {
		return base
	}
	return &baseLoginTransport{base: base, instance: instance, login: login}
}

// baseLoginTransport is the transport [withBaseLogin] builds.
type baseLoginTransport struct {
	base     http.RoundTripper
	instance *url.URL
	login    *url.Userinfo
}

// RoundTrip adds the login to a copy of the request, since a transport may not
// change the one it is given. A request with an Authorization header of its
// own keeps that one.
func (t *baseLoginTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Authorization") == "" && t.neverLeft(req) {
		password, _ := t.login.Password()
		req = req.Clone(req.Context())
		req.SetBasicAuth(t.login.Username(), password)
	}
	return t.base.RoundTrip(req)
}

// neverLeft reports whether req and every request it was redirected from went
// to the instance's own scheme, host and port. A chain that left and came back
// goes to a path another host chose, which [credentialSafeRedirect] refuses
// the token for the same reason, and a subdomain is where an object store
// answers with a signed URL that an Authorization header breaks.
func (t *baseLoginTransport) neverLeft(req *http.Request) bool {
	for {
		if req.URL.Scheme != t.instance.Scheme || FoldHostCase(req.URL.Host) != FoldHostCase(t.instance.Host) {
			return false
		}
		if req.Response == nil || req.Response.Request == nil {
			return true
		}
		req = req.Response.Request
	}
}

// InstanceURL returns the instance's address as it was configured, without
// the login it may have carried, so it can be shown.
func (c *Client) InstanceURL() string { return c.baseURL }
