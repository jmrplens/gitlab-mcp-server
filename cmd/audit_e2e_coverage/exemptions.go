// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// ratchetEnabled is the switch the static gate's ratchet turns on with.
//
// It ships off. While the old suite is being ported, most catalog actions
// have no scenario in test/e2e/gitlab yet and the harness exports nothing
// uses, and a gate that failed on both would fail on every push until the
// port was complete. It is turned on in the step that makes the new job the
// release gate, after which every catalog action needs a scenario or an
// entry in [exemptedActions], and every harness export needs a consumer.
const ratchetEnabled = true

// actionExemption records why a catalog action has no scenario in any
// package that could run it.
type actionExemption struct {
	// Category says what kind of exemption this is, so a reader can tell the
	// kinds apart without reading every reason.
	Category string
	// Reason says why, in the words a reviewer needs to judge whether it
	// still holds.
	Reason string
}

// Exemption categories. The set is small on purpose: an action nothing can
// run on a Docker instance is the only honest exemption, and "not yet
// written" is a category so that a backlog is a declaration rather than a
// silence.
const (
	// categoryGitLabComOnly is an action this server serves only on
	// GitLab.com, which test/e2e/orbit covers against the real instance.
	categoryGitLabComOnly = "gitlab-com-only"
	// categoryNoFixture is an action whose precondition no Docker fixture can
	// provide: a Geo secondary, an identity provider, an importer credential.
	categoryNoFixture = "no-fixture"
	// categoryNotYetWritten is a scenario that is owed, named so the backlog
	// is visible in the gate rather than hidden in a silence.
	categoryNotYetWritten = "not-yet-written"
)

// offlineTransferExemption is why no scenario reads, starts or imports an
// offline transfer export: each needs an object storage bucket GitLab can
// reach. The list has a scenario with the flag and setting turned on.
var offlineTransferExemption = actionExemption{
	Category: categoryNoFixture,
	Reason: "an offline transfer export is written to, and an import read from, an object storage bucket GitLab reaches " +
		"with the credentials the call gives (lib/api/offline_transfers.rb): no Docker instance has one; with the flags " +
		"and settings on, a Community Edition instance answers the export with 422 Unable to access object storage bucket " +
		"after dialing out and an Enterprise Edition one with 404, and with no export there is no ID " +
		"the read could name other than one GitLab answers with the generic 404. The two lists, and the cancel's refusal of an ID no export has, have scenarios.",
}

// orbitExclusionExemption is why no scenario excludes a group from Orbit or
// lifts the exclusion yet. GitLab prevents update_knowledge_graph_setting on
// an instance whose Orbit service is not configured
// (admin_knowledge_graph_settings_available in
// ee/app/policies/ee/global_policy.rb), and the suite's Enterprise Edition
// instance configures none, so both writes are refused there. The
// configuration is a setting of gitlab.rb and the writes need nothing else
// than an administrator and the licensed instance the suite has, so the
// scenario is owed rather than impossible.
var orbitExclusionExemption = actionExemption{
	Category: categoryNotYetWritten,
	Reason: "GitLab serves orbitExcludedGroupCreate and orbitExcludedGroupDestroy to an administrator once the instance's " +
		"Orbit service is configured (gitlab_rails['orbit_enabled'] in gitlab.rb) and its Premium or Ultimate license makes it " +
		"eligible (ee/app/policies/ee/global_policy.rb). The Enterprise Edition instance of test/e2e/docker-compose.yml sets " +
		"no Orbit configuration, which would also start Orbit's hourly indexing run on it for every other scenario, so " +
		"until the suite configures Orbit on an instance of its own GitLab answers both writes with its generic refusal.",
}

// exemptedActions holds every catalog action without a scenario, each with a
// category and a reason.
//
// It ships empty. The ratchet reads it only once [ratchetEnabled] is on, but
// a stale entry is a finding on every run: an entry naming an action the
// catalog no longer has, or one a package can now run, leaves a claim behind
// that a later reader would trust.
//
// The four guided flows were held here, under a category of their own for an
// action a scenario reached by naming its tool, because the harness could not
// spell a standalone action. It can, so their scenarios name typed constants
// like every other, and the category went with them: an action a scenario
// drives is one this gate can see.
var exemptedActions = map[string]actionExemption{
	"orbit.instance_start_trial": {
		Category: categoryNoFixture,
		Reason: "GitLab enables start_orbit_trial on the instance only for an administrator of an instance whose Orbit " +
			"service is configured and whose license is an online cloud license CustomersDot recognizes, for Premium or " +
			"Ultimate and without the orbit_promo add-on (orbit_instance_trial_offered in ee/app/policies/ee/global_policy.rb), " +
			"and CustomersDot then starts a trial billed to the instance: the Docker instance's license is an offline one no " +
			"CustomersDot knows, so GitLab answers every call with its generic refusal, which says nothing about the action.",
	},
	"orbit.exclude_group":         orbitExclusionExemption,
	"orbit.unexclude_group":       orbitExclusionExemption,
	"admin.offline_export_get":    offlineTransferExemption,
	"admin.offline_export_create": offlineTransferExemption,
	"admin.offline_import_create": offlineTransferExemption,
	"admin.import_restore_github_updates": {
		Category: categoryNoFixture,
		Reason: "POST /projects/:id/import/github/sync/restore reconnects a project imported from github.com with continuous " +
			"sync, after GitLab disconnected it because GitHub refused the stored token (ee/lib/ee/api/import_github.rb): it " +
			"needs a GitHub repository, a token GitHub then revokes and the github_continuous_import flag, and GitLab answers " +
			"404 for any other project, as it does for one that does not exist.",
	},
	"vulnerability.sast_scan": {
		Category: categoryNoFixture,
		Reason: "POST /projects/:id/security_scans/sast/:sast_endpoint relays the file to GitLab.com's SAST scanner service " +
			"through Cloud Connector (ee/lib/api/security_scans.rb): GitLab answers 401 unless the project's security scans API " +
			"is enabled and a Cloud Connector token for security_scans is issued, and the permission is assignable only on " +
			"GitLab.com (assignable_when saas). No Docker instance reaches the scanner, so a scenario could assert only the " +
			"refusal, and that refusal says nothing about the action.",
	},
	"project.secrets_manager_token_create": {
		Category: categoryNoFixture,
		Reason: "POST /projects/:id/secrets_manager/access_token mints a token for the project's secrets manager, which " +
			"only an OpenBao server behind the instance can provision; no Docker instance runs one, so the manager is never " +
			"active. GitLab then answers not_found!, as it does while the secrets_manager_api_access flag is off " +
			"(ee/lib/api/secrets_management/access_tokens.rb), the plain 404 a route it does not mount answers identically, " +
			"so a scenario could assert only a refusal that says nothing about the action.",
	},
	"group.secrets_manager_token_create": {
		Category: categoryNoFixture,
		Reason: "POST /groups/:id/secrets_manager/access_token mints a token for the group's secrets manager, which " +
			"only an OpenBao server behind the instance can provision; no Docker instance runs one, so the manager is never " +
			"active. GitLab then answers not_found!, as it does while the secrets_manager_api_access flag is off " +
			"(ee/lib/api/secrets_management/access_tokens.rb), the plain 404 a route it does not mount answers identically, " +
			"so a scenario could assert only a refusal that says nothing about the action.",
	},
}

// assertedFloors is the fewest actions each runtime must have asserted on
// some surface for -check to pass, keyed by the -runtime selector.
//
// It ships at zero for every runtime: the floors are recorded once the new
// suite covers what the old one did, and raised as the port proceeds. A
// runtime with no entry has no floor.
var assertedFloors = map[string]int{}

// fineGrainedFloors is the least each runtime's sessions on a fine-grained
// token must show for -check to pass, keyed by the -runtime selector like
// [assertedFloors], and applied to a live run alone ([checkFineGrained]).
//
// The figures are what issue 952's scenarios reach on GitLab 19.4.1, each
// runtime's the fewest any of its runs reached, so a run passes them only if
// the fine-grained scenarios ran and saw both halves: actions served, and
// actions no fine-grained token reaches refused for the credential before
// anything reached GitLab. The fine-grained sessions are those scenarios'
// alone, so a run of them by name reaches the figures a complete run does,
// which is how the EE figure was measured again once the attestation
// scenario pinned the flag its routes answer behind.
//
// They have to hold on a release the table was not recorded from as well,
// since the complete runs and CI's run pull the latest images and a scenario
// asserts what that release decides there rather than skipping. So the
// refused floor counts only the cells of actions the table denies to every
// fine-grained token, which every phase withholds: on CE the branch rule list
// and the work item create, on EE those and the epic read, the security
// attribute create and the vulnerability count, three surfaces each. The
// write a grant does not reach (a branch create) is withheld only where the
// grant decides the calls and is GitLab's own refusal elsewhere, so its three
// cells are not counted. From 19.6 the read of a public issue's links is the
// same kind of cell: its route authenticates, so it is withheld where the
// grant decides the calls and refused by GitLab elsewhere (issue 1891), and
// its three cells are counted in neither floor; an older release still serves
// it, which only adds three asserted cells above the floor. Every asserted
// cell is a call a scenario makes in every phase, on each of the three
// surfaces: the eight actions the common scenarios run besides the issue
// links, and on EE the attestation list and the vulnerability list too. The
// one public read among them, the attestations, is served whether or not the
// grant decides the listing; only the assertion that the listing leaves it
// out waits for a phase that decides it.
var fineGrainedFloors = map[string]fineGrainedFloor{
	"ce": {Asserted: 24, Refused: 6},
	"ee": {Asserted: 30, Refused: 15},
}

// declaredCategories is the set a category must belong to, so a typo does
// not invent a fourth kind of exemption.
var declaredCategories = map[string]bool{
	categoryGitLabComOnly: true,
	categoryNoFixture:     true,
	categoryNotYetWritten: true,
}
