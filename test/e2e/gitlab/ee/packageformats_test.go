// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// packageformats_test.go covers the dependency proxy for packages through
// the server: the Maven file and the npm tarball a project's proxy would
// fetch from its upstream. A fresh project configures no upstream, so each
// download is held to GitLab's refusal, which says the request reached the
// proxy route with the authentication it reads and the licensed instance
// answered it.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/packageformats"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// absentProxyPackage is the package the proxy is asked for, which no
// upstream is configured to serve.
const absentProxyPackage = "e2e-absent-proxy-package-0a1b2c"

// TestDependencyProxyPackages_WithoutAnUpstream_AreRefused asks the proxy of
// a fresh project, on every surface, for a Maven file and an npm tarball, and
// holds both to a refusal.
func TestDependencyProxyPackages_WithoutAnUpstream_AreRefused(t *testing.T) {
	e := harness.New(t)

	harness.SurfacesWith(e, func(e *harness.Env) fixture.Project {
		return fixture.NewProject(e, fixture.WithNamePrefix("depproxypkg"))
	}, func(e *harness.Env, surface harness.Surface, project fixture.Project) {
		s := e.On(surface)
		scope := map[string]any{"project_id": project.IDParam()}
		for _, call := range []struct {
			id     harness.ActionID
			params map[string]any
		}{
			{actionDependencyProxyMavenDownload, withParams(scope, map[string]any{"path": "org/e2e/" + absentProxyPackage + "/1.0.0", "file_name": absentProxyPackage + "-1.0.0.jar"})},
			{actionDependencyProxyNpmDownload, withParams(scope, map[string]any{"package_name": absentProxyPackage, "file_name": absentProxyPackage + "-1.0.0.tgz"})},
		} {
			e.Run(string(call.id), func(e *harness.Env) {
				_, err := harness.Try[packageformats.DownloadOutput](s.In(e), call.id, call.params)
				switch {
				case err == nil:
					e.T.Errorf("%s answered a file from a proxy with no upstream", call.id)
				case !harness.RefusedByGitLab(err):
					e.T.Errorf("%s did not reach the proxy: %s", call.id, firstLine(err.Error()))
				default:
					e.T.Logf("%s without an upstream is refused: %s", call.id, firstLine(err.Error()))
				}
			})
		}
	})
}
