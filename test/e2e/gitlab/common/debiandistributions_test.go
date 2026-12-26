// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// debiandistributions_test.go covers the Debian distributions of a project
// and of a group through the server: create one, find it in the listing,
// read it and its signing key, change its suite, delete it and see the read
// refused, once per surface on each container. GitLab serves both behind
// feature flags that are off by default, so the scenario pins them on for
// its length and puts them back.

package common

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/debiandistributions"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The flags GitLab serves a project's and a group's Debian distributions
// behind (lib/api/project_debian_distributions.rb and
// group_debian_distributions.rb), both off by default.
const (
	flagDebianPackages      = "debian_packages"
	flagDebianGroupPackages = "debian_group_packages"
)

// debianDistributionActions are the six actions of one container's
// distributions, and the parameter that names the container.
type debianDistributionActions struct {
	scope                                         string
	list, get, keyGet, create, update, deleteDist harness.ActionID
}

// projectDebianActions and groupDebianActions are the two halves.
var (
	projectDebianActions = debianDistributionActions{
		scope: "project_id", list: actionDebianDistributionList, get: actionDebianDistributionGet, keyGet: actionDebianDistributionKeyGet,
		create: actionDebianDistributionCreate, update: actionDebianDistributionUpdate, deleteDist: actionDebianDistributionDelete,
	}
	groupDebianActions = debianDistributionActions{
		scope: "group_id", list: actionGroupDebianDistributionList, get: actionGroupDebianDistributionGet, keyGet: actionGroupDebianDistributionKeyGet,
		create: actionGroupDebianDistributionCreate, update: actionGroupDebianDistributionUpdate, deleteDist: actionGroupDebianDistributionDelete,
	}
)

// debianFixture is a group and a project inside it, each holding the
// distributions of one half.
type debianFixture struct {
	group   fixture.Group
	project fixture.Project
}

// TestDebianDistributions_ProjectAndGroup_Lifecycle pins both flags on and,
// on every surface, walks the lifecycle of a distribution of the project and
// one of the group. A flag this GitLab does not define belongs to a release
// the API predates, and the scenario logs it and stops.
func TestDebianDistributions_ProjectAndGroup_Lifecycle(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.NeedAdmin), harness.Locks(harness.LockInstanceGlobal))

	// sequential: a flag this GitLab lacks ends the scenario
	for _, flag := range []string{flagDebianPackages, flagDebianGroupPackages} {
		if !fixture.FeatureDefined(e, flag) {
			e.T.Logf("this GitLab does not define %s, so the Debian distributions API is not in this release", flag)
			return
		}
	}
	fixture.PinFeature(e, flagDebianPackages, true)
	fixture.PinFeature(e, flagDebianGroupPackages, true)

	harness.SurfacesWith(e, func(e *harness.Env) debianFixture {
		group := fixture.NewGroup(e, fixture.WithGroupNamePrefix("debiandist"))
		return debianFixture{group: group, project: fixture.NewProject(e, fixture.InGroup(group), fixture.WithNamePrefix("debiandist"))}
	}, func(e *harness.Env, surface harness.Surface, f debianFixture) {
		s := e.On(surface)
		codename := "e2e" + strings.ReplaceAll(string(surface), "_", "")
		assertDebianDistributionLifecycle(e, s, projectDebianActions, f.project.IDParam(), codename+"p")
		assertDebianDistributionLifecycle(e, s, groupDebianActions, f.group.IDParam(), codename+"g")
	})
}

// assertDebianDistributionLifecycle creates a distribution in the container,
// finds it in the listing, reads it and its key, changes its suite, deletes
// it, and holds the read after the delete to GitLab's 404.
func assertDebianDistributionLifecycle(e *harness.Env, s *harness.Session, a debianDistributionActions, container any, codename string) {
	e.T.Helper()
	scope := map[string]any{a.scope: container}
	named := withParams(scope, map[string]any{"codename": codename})
	// The suites carry the codename because GitLab refuses a suite another
	// distribution of the container already uses, and the surfaces share the
	// container: one that stopped before its delete would refuse the next.
	unstable, nextSuite := codename+"-unstable", codename+"-testing"

	created := harness.Do[debiandistributions.Output](s, a.create, withParams(named, map[string]any{
		"suite": unstable, "components": []string{"main"}, "architectures": []string{"amd64"},
	}))
	if created.Codename != codename || created.Suite != unstable || !slices.Contains(created.Components, "main") || !slices.Contains(created.Architectures, "amd64") {
		e.T.Errorf("%s answered %+v, want %s in %s with main and amd64", a.create, created, codename, unstable)
	}

	listed := harness.Do[debiandistributions.ListOutput](s, a.list, scope)
	if !slices.ContainsFunc(listed.Distributions, func(d debiandistributions.Output) bool { return d.Codename == codename }) {
		e.T.Errorf("%s does not hold %s: %+v", a.list, codename, listed.Distributions)
	}
	got := harness.Do[debiandistributions.Output](s, a.get, named)
	if got.ID != created.ID {
		e.T.Errorf("%s answered %+v, want distribution %d", a.get, got, created.ID)
	}
	// GitLab generates a distribution's signing key in a Sidekiq job the
	// create enqueues (Packages::Debian::GenerateDistributionWorker), and
	// answers the key route 404 until that job has run.
	key := harness.Eventually(s, a.keyGet, named, 2*time.Second, 2*time.Minute, func(k debiandistributions.KeyOutput) bool {
		return k.PublicKey != ""
	})
	if !strings.Contains(key.PublicKey, "BEGIN PGP PUBLIC KEY BLOCK") {
		e.T.Errorf("%s answered %q, want an armored public key", a.keyGet, firstLine(key.PublicKey))
	}

	updated := harness.Do[debiandistributions.Output](s, a.update, withParams(named, map[string]any{"suite": nextSuite}))
	if updated.ID != created.ID || updated.Suite != nextSuite {
		e.T.Errorf("%s answered %+v, want distribution %d in %s", a.update, updated, created.ID, nextSuite)
	}

	harness.DoVoid(s, a.deleteDist, named)
	refused := harness.Refused(s, a.get, named, harness.FailureNotFound)
	e.T.Logf("the read of %s after its delete is refused: %s", codename, firstLine(refused))
}
