// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package gitlab

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
)

// enterpriseVersionSuffix ends the version an Enterprise Edition build
// reports. A Community Edition version carries none, and neither does every
// Enterprise Edition one (a pre-release reads the same on both), so only its
// presence says anything.
const enterpriseVersionSuffix = "-ee"

// unmountedRouteError is the error GitLab's API answers a path no route is
// mounted at with, to every caller and before it looks at the credential. A
// missing object is answered with a message instead, and a proxy in front of
// GitLab with a page of its own.
const unmountedRouteError = "404 Not Found"

// licenseBodyBytes is how much of an answer to GET /license is read: enough
// for the license an administrator is shown, and an error is a line.
const licenseBodyBytes = 64 << 10

// Build returns the build of the instance as far as it is known, asking
// nothing. GitLab.com is told by its host. Anywhere else the version answer
// says it (its enterprise field, or the -ee a version ends with),
// and where that says nothing, what [Client.ResolveBuild] learned from the
// license route.
func (c *Client) Build() edition.Build {
	if c.runsGitLabDotCom() {
		return edition.BuildGitLabDotCom
	}
	if enterprise := c.enterprise.Load(); enterprise != nil {
		if *enterprise {
			return edition.BuildEnterprise
		}
		return edition.BuildCommunity
	}
	if strings.HasSuffix(c.Version(), enterpriseVersionSuffix) {
		return edition.BuildEnterprise
	}
	return edition.Build(c.build.Load()) //#nosec G115 -- only an edition.Build is stored
}

// runsGitLabDotCom reports whether the instance is GitLab.com as GitLab itself
// decides it for the features it gives no other instance (Gitlab.com? in
// lib/gitlab.rb): by its host, or by one below it, which is how GitLab runs its
// staging instances. A GitLab reached through another host is not told from a
// self-managed one.
func (c *Client) runsGitLabDotCom() bool {
	if c.IsGitLabDotCom() {
		return true
	}
	address, err := url.Parse(c.baseURL)
	return err == nil && strings.HasSuffix(strings.ToLower(address.Hostname()), "."+GitLabDotComHost)
}

// ResolveBuild returns the build of the instance, asking GitLab for what is
// not known yet and [edition.BuildUnknown] when it does not say.
//
// GET /version is asked first, unless it was answered or the token was refused
// it, which asking again does not change. Where it left the build open, the
// status of GET /license decides: the route is Enterprise Edition's, mounted
// whether or not the instance has a license, so that build answers it to
// everybody, with the license, with null or with a refusal, while a Community
// Edition build answers that no such route exists. That is what tells the two
// apart for a fine-grained token that may not read the version, and only
// GitLab's own answers count ([buildFromLicense]).
func (c *Client) ResolveBuild(ctx context.Context) edition.Build {
	return c.resolveBuild(ctx, false, false)
}

// resolveBuild is [Client.ResolveBuild] for a caller that has just asked for
// the version and was not answered, or has just asked for the license, whose
// answer [Client.tierFromLicense] reads the build from. Neither is asked again.
func (c *Client) resolveBuild(ctx context.Context, versionUnanswered, licenseAsked bool) edition.Build {
	if build := c.Build(); build != edition.BuildUnknown {
		return build
	}
	if _, refused := c.VersionRefusal(); !refused && !versionUnanswered && c.version.Load() == nil {
		if _, err := c.versionDirect(ctx); err != nil {
			slog.DebugContext(ctx, "the instance did not answer the version read its build comes with", "error", err)
		}
		if build := c.Build(); build != edition.BuildUnknown {
			return build
		}
	}
	if licenseAsked {
		return edition.BuildUnknown
	}
	build, err := c.licenseRouteBuild(ctx)
	if err != nil {
		slog.DebugContext(ctx, "the instance did not answer the license read its build is told from", "error", err)
	}
	c.learnBuild(build)
	return build
}

// learnBuild keeps a build an answer told, and nothing when it told none.
func (c *Client) learnBuild(build edition.Build) {
	if build != edition.BuildUnknown {
		c.build.Store(uint32(build))
	}
}

// licenseRouteBuild asks GET /license once, without the retries of the SDK
// client, and reads the build from how it was answered.
func (c *Client) licenseRouteBuild(ctx context.Context) (edition.Build, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.baseURL, "/")+"/api/v4/license", http.NoBody)
	if err != nil {
		return edition.BuildUnknown, err
	}
	c.setAuthHeader(req)
	resp, err := c.healthClient.Do(req)
	if err != nil {
		return edition.BuildUnknown, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, licenseBodyBytes))
	if err != nil {
		return edition.BuildUnknown, err
	}
	return buildFromLicense(resp.StatusCode, body), nil
}

// buildFromLicense reads the build from an answer to GET /license. A 200
// carrying a license or null, and a 401 or 403 in the shape GitLab's API
// refuses in, are the route answering, which only an Enterprise Edition build
// has. A 404 is Community Edition only when it is the API saying that no route
// is mounted there. Anything else, a proxy's page, a 404 of another shape or a
// server error among them, says nothing about the build.
func buildFromLicense(status int, body []byte) edition.Build {
	var refusal struct {
		Error   string `json:"error"`
		Message any    `json:"message"`
	}
	if json.Unmarshal(body, &refusal) != nil {
		return edition.BuildUnknown
	}
	switch status {
	case http.StatusOK:
		if bytes.Equal(bytes.TrimSpace(body), []byte("null")) || bytes.Contains(body, []byte(`"plan"`)) {
			return edition.BuildEnterprise
		}
	case http.StatusUnauthorized, http.StatusForbidden:
		if refusal.Error != "" || refusal.Message != nil {
			return edition.BuildEnterprise
		}
	case http.StatusNotFound:
		if refusal.Error == unmountedRouteError {
			return edition.BuildCommunity
		}
	}
	return edition.BuildUnknown
}
