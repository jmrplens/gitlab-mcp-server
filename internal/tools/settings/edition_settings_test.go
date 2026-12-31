// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package settings

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/testutil"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// licensedOnEveryBuild are the settings described with a license that a
// Community Edition declares and saves, so an update takes them anywhere.
var licensedOnEveryBuild = []string{
	"dependency_management_settings", "observability_backend_ssl_verification_enabled", "pages_extra_deployments_default_expiry_seconds",
}

// TestEnterpriseSettings_AreSettingsOfTheEnterpriseRoute verifies that every
// setting said to need a build or a license is one the update route of the
// pinned live record, an Enterprise Edition one, declares and this server
// sends, named once.
func TestEnterpriseSettings_AreSettingsOfTheEnterpriseRoute(t *testing.T) {
	declared := declaredUpdateParams(t)
	modeled := modeledSettingKeys()
	seen := map[string]string{}
	for need, names := range enterpriseSettings {
		for _, name := range names {
			if before, twice := seen[name]; twice {
				t.Errorf("%s is said to need %s and %s", name, before, need)
			}
			seen[name] = need
			if _, ok := declared[name]; !ok {
				t.Errorf("%s is no param of the route", name)
			}
			_, sent := modeled[name]
			_, own := unmodeledSettings[name]
			if !sent && !own {
				t.Errorf("%s is no setting an update sends", name)
			}
		}
	}
	if got, want := len(EditionNeeds()), len(seen); got != want {
		t.Errorf("EditionNeeds() names %d settings, want %d", got, want)
	}
	for name, want := range map[string]string{
		"maintenance_mode":        toolutil.NeedsInstanceRegistrationFeatures,
		"mirror_max_capacity":     toolutil.NeedsInstanceRegistrationFeatures,
		"enforce_pipl_compliance": toolutil.NeedsGitLabDotCom,
		"elasticsearch_url":       toolutil.NeedsEnterpriseBuild,
	} {
		t.Run(name, func(t *testing.T) {
			if need := EditionNeeds()["settings."+name]; need != want {
				t.Errorf("%s needs %q, want %q", name, need, want)
			}
		})
	}
}

// TestSettingSpec_Does_NamesWhatStandsInForTheLicense verifies what a setting
// says of the license it needs: the license alone, and registration features
// beside it for one they open.
func TestSettingSpec_Does_NamesWhatStandsInForTheLicense(t *testing.T) {
	for name, tc := range map[string]struct {
		spec settingSpec
		want string
	}{
		"none":                  {flag("Audits it."), "Audits it."},
		"a license":             {flag("Audits it.").premium(), "Audits it. Premium license."},
		"registration features": {flag("Audits it.").premium().orRegistration(), "Audits it. Premium license, or registration features turned on."},
	} {
		t.Run(name, func(t *testing.T) {
			if got := tc.spec.does(); got != tc.want {
				t.Errorf("does() = %q, want %q", got, tc.want)
			}
		})
	}
	if does := knownSettings()["maintenance_mode"].does(); !strings.HasSuffix(does, "or registration features turned on.") {
		t.Errorf("maintenance_mode says %q, want it to name registration features", does)
	}
}

// TestEnterpriseSettings_AgreeWithWhatEachSettingSays verifies the two places
// that speak of a license against each other: a setting withheld without one
// says so where it is described, never a lower one, and a setting described
// with a license is one Community Edition does not have, but for the three it
// does.
func TestEnterpriseSettings_AgreeWithWhatEachSettingSays(t *testing.T) {
	needs := EditionNeeds()
	for name, spec := range knownSettings() {
		need, named := needs["settings."+name]
		if spec.tier != "" && named == slices.Contains(licensedOnEveryBuild, name) {
			t.Errorf("%s is described as %s: said to need the build or a license = %t", name, spec.tier, named)
		}
		if need != needsPremium && need != needsUltimate {
			continue
		}
		if edition.TierFromEdition(spec.tier) < edition.TierFromEdition(need) {
			t.Errorf("%s is withheld below %s and described as %q", name, need, spec.tier)
		}
	}
}

// TestGitLabDotComSettings_AreTheOnesDescribedAsSuch verifies that a setting
// said to work on GitLab.com alone is offered there alone, and the reverse,
// but for one nothing here describes. The limits of resource usage and the
// address and key of the observability provisioner are GitLab.com's in
// GitLab's pages and not in its code, which reads them on any instance.
func TestGitLabDotComSettings_AreTheOnesDescribedAsSuch(t *testing.T) {
	const undescribed = "check_namespace_plan"
	needs, described := EditionNeeds(), 0
	for name, spec := range knownSettings() {
		says := strings.Contains(spec.about, "GitLab.com only.")
		if says {
			described++
		}
		if withheld := needs["settings."+name] == toolutil.NeedsGitLabDotCom; withheld != says {
			t.Errorf("%s is said to work on GitLab.com alone = %t, and offered there alone = %t", name, says, withheld)
		}
	}
	if _, known := knownSettings()[undescribed]; known || needs["settings."+undescribed] != toolutil.NeedsGitLabDotCom {
		t.Errorf("%s is described = %t and needs %q, want it undescribed and to need GitLab.com", undescribed, known, needs["settings."+undescribed])
	}
	if got, want := len(enterpriseSettings[toolutil.NeedsGitLabDotCom]), described+1; got != want {
		t.Errorf("%d settings are offered on GitLab.com alone, want the %d described as such and %s", got, described, undescribed)
	}
	for _, name := range []string{"resource_usage_limits", "o11y_provisioner_url", "o11y_provisioner_api_key"} {
		t.Run(name, func(t *testing.T) {
			if need, named := needs["settings."+name]; named {
				t.Errorf("%s needs %q, want it offered everywhere", name, need)
			}
		})
	}
}

// assertTaken checks what out says of the setting name: that the instance takes
// it when want is empty, and otherwise that it begins with want and is not
// listed among the ones to look up.
func assertTaken(t *testing.T, out GetOutput, name, want string) {
	t.Helper()
	about := out.About[name]
	switch {
	case want == "":
		if strings.Contains(about, "Not taken here") {
			t.Errorf("About[%s] = %q, want it taken", name, about)
		}
	case !strings.HasPrefix(about, want):
		t.Errorf("About[%s] = %q, want it to begin %q", name, about, want)
	case slices.Contains(out.Undescribed, name):
		t.Errorf("%s is listed as one to look up", name)
	}
}

// TestGet_NamesOfSettingsTheInstanceDoesNotTake_SayWhatEachNeeds reads named
// settings as each instance: one it does not take is said to need the build or
// the license it does, in front of what the setting does where that is known,
// and is not listed among the ones to look up.
func TestGet_NamesOfSettingsTheInstanceDoesNotTake_SayWhatEachNeeds(t *testing.T) {
	const (
		community      = `{"version":"19.7.0","enterprise":false}`
		enterprise     = `{"version":"19.7.0-ee","enterprise":true}`
		noBuild        = "Not taken here: it needs GitLab Enterprise Edition, and this GitLab is Community Edition, which does not have it."
		noRegistration = "Not taken here: it needs GitLab Premium or Ultimate, or a self-managed Enterprise Edition with registration features turned on, and this GitLab is Community Edition, which does not have it."
		notDotCom      = "Not taken here: it needs GitLab.com, and this instance is not GitLab.com."
		noLicense      = "Not taken here: it needs GitLab Premium or Ultimate, and this GitLab is Community Edition, which takes no license."
		detected       = "Not taken here: it needs GitLab Premium or Ultimate, and this instance's tier was detected as GitLab Free."
	)
	for _, tc := range []struct {
		name    string
		version string
		tier    edition.Tier
		// search is client-go's and described nowhere here, forwarding is
		// GitLab's own route's, and availability is described here.
		search, forwarding, availability string
		// maintenance comes with registration features too, and pipl is
		// GitLab.com's alone.
		maintenance, pipl string
	}{
		{name: "Community Edition", version: community, search: noBuild, forwarding: noLicense, availability: noBuild, maintenance: noRegistration, pipl: notDotCom},
		{name: "Enterprise Edition without a license", version: enterprise, forwarding: detected, pipl: notDotCom},
		{name: "Premium", version: enterprise, tier: edition.Premium, pipl: notDotCom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := testutil.NewTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/version") {
					testutil.RespondJSON(w, http.StatusOK, tc.version)
					return
				}
				testutil.RespondJSON(w, http.StatusOK, `{"signup_enabled":true}`)
			}))
			client.ResolveBuild(t.Context())
			client.SetTier(tc.tier)
			out, err := Get(t.Context(), client, GetInput{Names: []string{"elasticsearch_url", "npm_package_requests_forwarding", "duo_availability", "maintenance_mode", "enforce_pipl_compliance"}})
			if err != nil {
				t.Fatalf("Get() error = %v", err)
			}
			for name, want := range map[string]string{
				"elasticsearch_url": tc.search, "npm_package_requests_forwarding": tc.forwarding, "duo_availability": tc.availability,
				"maintenance_mode": tc.maintenance, "enforce_pipl_compliance": tc.pipl,
			} {
				assertTaken(t, out, name, want)
			}
			if does := unmodeledSettings["duo_availability"]; !strings.HasSuffix(out.About["duo_availability"], does.describe()) {
				t.Errorf("About[duo_availability] = %q, want it to end with what it does", out.About["duo_availability"])
			}
		})
	}
}
