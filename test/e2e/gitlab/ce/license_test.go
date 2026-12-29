// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// license_test.go covers the license API on an instance that has no license,
// which is the one answer the ee package can never see: withheld on Community
// Edition, whose build has no such API, and refused by GitLab, or answered with
// none, on an Enterprise Edition image nobody licensed.

package ce

import (
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// actionLicenseGet reads the installed license through the admin group.
const actionLicenseGet harness.ActionID = "admin.license_get"

// TestLicense_UnlicensedInstanceHasNone runs admin.license_get on every
// surface and asserts the answer of an instance with no license. Community
// Edition has no license API, so the action is withheld there and the refusal
// says which build it needs. An Enterprise image left unlicensed serves it, and
// GitLab answers an empty license, which the action reports as none installed,
// or 403 to a token without the right.
//
// Replaces: TestMeta_AdminLicenseGetCE
func TestLicense_UnlicensedInstanceHasNone(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)

		if e.Runtime().Build == edition.BuildCommunity {
			assertNamesTheBuild(e, surface, actionLicenseGet, harness.Withheld(s, actionLicenseGet, nil))
			return
		}

		text := harness.ExpectToolError(s, actionLicenseGet, nil, "license")
		if !strings.Contains(text, "403") && !strings.Contains(text, "none installed") {
			e.T.Errorf("the unlicensed instance answered %s with something other than a missing license: %q", actionLicenseGet, text)
		}
	})
}
