// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectsecurityreads_test.go covers two project reads of the paid tiers
// that a Docker instance answers without a feature it lacks: the
// certificates attestations are signed with, which a project that signed
// nothing lists empty once the slsa_provenance_statement flag is on, and
// whether the Dependency Firewall is on, which
// GitLab answers with its 404 and the entity while the
// dependency_firewall_access flag is off. The Secrets Manager token beside
// them is an exemption: with no OpenBao, GitLab answers it only with a plain
// 404 any unmounted route gives.

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/attestations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dependencyfirewall"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The two reads this file drives.
const (
	actionAttestationSigningCertificateList harness.ActionID = "attestation.signing_certificate_list"
	actionDependencyFirewallEnablement      harness.ActionID = "project.dependency_firewall_enablement"
)

// TestAttestations_SigningCertificates_ListNoneForAnUnsignedProject lists
// the signing certificates of a fresh project of each surface's own, which
// signed nothing. The route sits behind the before block of the attestations
// API, which answers 404 while the slsa_provenance_statement flag is off for
// the project, as it ships, so the test first holds that refusal to naming
// the flag and then pins the flag on for its length under the
// instance-global lock, as the attestation listing's scenario does.
func TestAttestations_SigningCertificates_ListNoneForAnUnsignedProject(t *testing.T) {
	e := harness.New(t,
		harness.Needs(harness.Tier(edition.Ultimate), harness.GitLabAtLeast(19, 6), harness.NeedAdmin),
		harness.Locks(harness.LockInstanceGlobal))

	if fixture.ReadFeature(e, attestations.FeatureFlag).On() {
		e.T.Logf("the instance already holds %s on, so the refusal half has nothing to observe", attestations.FeatureFlag)
	} else {
		project := fixture.NewProject(e, fixture.WithNamePrefix("signcertsoff"))
		refused := harness.Refused(e.On(harness.SurfaceDynamic), actionAttestationSigningCertificateList,
			map[string]any{"project_id": project.IDParam()}, harness.FailureNotFound)
		assertMentions(e, "the signing certificates refused with the flag off", refused, attestations.FeatureFlag, "admin.feature_set")
	}

	fixture.PinFeature(e, attestations.FeatureFlag, true)

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("signcerts"))
		listed := harness.Do[attestations.SigningCertificateListOutput](s, actionAttestationSigningCertificateList,
			map[string]any{"project_id": project.IDParam()})
		if len(listed.Certificates) != 0 {
			e.T.Errorf("signing_certificate_list answered %+v for a project that signed nothing, want none", listed.Certificates)
		}
	})
}

// TestDependencyFirewall_Enablement_ReadsTheFirewallOff reads the
// Dependency Firewall status of a fresh project of each surface's own:
// served, the firewall is off; with the dependency_firewall_access flag off,
// as it ships, GitLab answers 404 with the route's own entity, enabled
// false, and only that answer makes the refusal name the flag: the handler
// reads the 404's body, and a 404 without the entity, which an unmounted
// route or a project GitLab does not find answers, names no flag.
func TestDependencyFirewall_Enablement_ReadsTheFirewallOff(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("depfwon"))
		status, err := harness.Try[dependencyfirewall.EnablementOutput](s, actionDependencyFirewallEnablement,
			map[string]any{"project_id": project.IDParam()})
		switch {
		case err == nil && status.Enabled:
			e.T.Errorf("dependency_firewall_enablement answered %+v for a fresh project, want the firewall off", status)
		case err == nil:
			e.T.Logf("GitLab served the read: the firewall is off")
		case harness.RefusedByGitLab(err):
			assertMentions(e, "the enablement refused with the flag off", err.Error(),
				dependencyfirewall.EnablementFeatureFlag, dependencyfirewall.EnablementEntityAnswer)
		default:
			e.T.Errorf("dependency_firewall_enablement did not reach GitLab: %v", err)
		}
	})
}
