// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

//go:build e2e

// projectsecurityreads_test.go covers three project actions of the paid
// tiers that a Docker instance answers without a feature it lacks: the
// certificates attestations are signed with, which a project that signed
// nothing lists empty; whether the Dependency Firewall is on, which GitLab
// answers with its 404 and the entity while the dependency_firewall_access
// flag is off; and a Secrets Manager token, which GitLab refuses for a
// project whose secrets manager is not provisioned (it needs OpenBao).

package ee

import (
	"testing"

	"github.com/jmrplens/gitlab-mcp-server/v3/internal/edition"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/attestations"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/dependencyfirewall"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/tools/secretsmanager"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/fixture"
	"github.com/jmrplens/gitlab-mcp-server/v3/test/e2e/internal/harness"
)

// The three reads and the token creation this file drives.
const (
	actionAttestationSigningCertificateList harness.ActionID = "attestation.signing_certificate_list"
	actionDependencyFirewallEnablement      harness.ActionID = "project.dependency_firewall_enablement"
	actionSecretsManagerTokenCreate         harness.ActionID = "project.secrets_manager_token_create"
)

// TestAttestations_SigningCertificates_ListNoneForAnUnsignedProject lists
// the signing certificates of a fresh project of each surface's own, which
// signed nothing.
func TestAttestations_SigningCertificates_ListNoneForAnUnsignedProject(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Ultimate), harness.GitLabAtLeast(19, 6)))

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
// as it ships, GitLab answers 404 and the refusal names the flag.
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
			assertMentions(e, "the enablement refused with the flag off", err.Error(), dependencyfirewall.EnablementFeatureFlag)
		default:
			e.T.Errorf("dependency_firewall_enablement did not reach GitLab: %v", err)
		}
	})
}

// TestSecretsManager_TokenCreate_RefusedWithoutAProvisionedManager asks for
// a Secrets Manager token for a fresh project of each surface's own, whose
// secrets manager nothing provisioned, and holds the call to GitLab's
// refusal.
func TestSecretsManager_TokenCreate_RefusedWithoutAProvisionedManager(t *testing.T) {
	e := harness.New(t, harness.Needs(harness.Tier(edition.Premium)))

	harness.EachSurface(e, func(e *harness.Env, surface harness.Surface) {
		s := e.On(surface)
		project := fixture.NewProject(e, fixture.WithNamePrefix("secretsmgr"))
		_, err := harness.Try[secretsmanager.AccessTokenOutput](s, actionSecretsManagerTokenCreate,
			map[string]any{"project_id": project.IDParam()})
		if !harness.RefusedByGitLab(err) {
			e.T.Fatalf("secrets_manager_token_create answered %v, want GitLab's refusal", err)
		}
		e.T.Logf("the token is refused: %s", firstLine(err.Error()))
	})
}
