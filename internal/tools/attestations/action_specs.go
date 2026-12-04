// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package attestations

import (
	gitlabclient "github.com/jmrplens/gitlab-mcp-server/v3/internal/gitlab"
	"github.com/jmrplens/gitlab-mcp-server/v3/internal/toolutil"
)

// ActionSpecs returns canonical specs for build attestation actions. The list
// and download routes are projected into the dynamic, meta, individual, and
// audit surfaces by the action catalog (ADR-0004). Each spec carries
// action-specific discovery metadata (Usage, supply-chain natural-language
// Aliases, canonical RelatedActions, ParameterGuidance, and an individual-tool
// "Returns: … See also: …" Description) per the 1:1 audit R-META requirement.
func ActionSpecs(client *gitlabclient.Client) []toolutil.ActionSpec {
	return []toolutil.ActionSpec{
		attestationReadSpec("list", toolutil.RouteAction(client, List), "gitlab_list_attestations"),
		attestationReadSpec("download", toolutil.RouteAction(client, Download), "gitlab_download_attestation"),
		attestationReadSpec("signing_certificate_list", toolutil.RouteAction(client, ListSigningCertificates), "gitlab_attestation_signing_certificate_list"),
	}
}

func attestationReadSpec(name string, route toolutil.ActionRoute, individualTool string) toolutil.ActionSpec {
	meta := attestationActionMeta[individualTool]

	return toolutil.NewReadActionSpec(name, route, toolutil.ActionSpecOptions{
		Aliases:              append([]string{individualTool}, meta.aliases...),
		Tags:                 []string{"security", "attestation"},
		Usage:                meta.usage,
		RelatedActions:       meta.related,
		ParameterGuidance:    meta.guidance,
		InputSchemaOverrides: meta.overrides,
		OpenWorld:            true,
		Edition:              "premium",
		OwnerPackage:         "attestations",
		IndividualTool: toolutil.IndividualToolSpec{
			Name:        individualTool,
			Title:       toolutil.TitleFromName(individualTool),
			Description: meta.description,
		},
	})
}

// attestationActionMetaEntry is the discovery metadata for one attestation
// action (1:1 audit R-META).
type attestationActionMetaEntry struct {
	usage       string
	aliases     []string
	related     []string
	guidance    map[string]toolutil.ParameterGuidance
	overrides   []toolutil.InputSchemaOverride
	description string
}

// subjectDigestPattern is the form of the subject_digest the list takes, the
// one [subjectDigest] accepts once the blanks around it are trimmed: 64 hex
// characters in either case, after an optional sha256: prefix in the lower
// case OCI writes. The schema publishes it so a model knows the form, and
// find's example fills the digest with a digest rather than the "value"
// GitLab refused (issue 1272).
const subjectDigestPattern = `^(sha256:)?[0-9A-Fa-f]{64}$`

// attestationActionMeta maps each individual attestation tool to its non-generic
// discovery metadata: action-specific Usage, distinctive supply-chain Aliases,
// canonical RelatedActions, ParameterGuidance, and the "Returns: … See also: …"
// individual-tool description.
var attestationActionMeta = map[string]attestationActionMetaEntry{
	"gitlab_list_attestations": {
		usage: "List SLSA build provenance attestations for a project artifact identified by its subject digest, one page at a time with page and per_page. Use this to discover which signed attestations exist for a built image or package before downloading one, and to obtain each attestation's IID, predicate type, and status. Requires an Ultimate license, and GitLab serves it only where the slsa_provenance_statement feature flag is enabled for the project, which it is not by default: a refusal on a project that exists says so rather than answering an empty list. Provide the project plus the artifact's SHA-256 digest, its 64 hex characters in either case, with or without a sha256: prefix.",
		aliases: []string{
			"list build attestations",
			"list slsa provenance",
			"list supply chain attestations",
			"find signed provenance for artifact",
			"show attestations for image digest",
		},
		related: []string{"attestation.download", "package.list", "project.get"},
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:     "scope_project",
				ValueSource:      "Project ID or full namespace path that owns the attested artifact.",
				ExampleBinding:   `params.project_id:"my-org/platform"`,
				CommonConfusions: []string{"Use the project that built and attested the artifact, not the registry or group path."},
			},
			"subject_digest": {
				SemanticRole:     "artifact_digest",
				ValueSource:      "Hex-encoded SHA-256 digest of the attested artifact: its 64 hex characters, in either case. An OCI-style sha256: prefix is accepted and removed, and the hex is lowered, before the request.",
				ExampleBinding:   `params.subject_digest:"5db1fee4b5703808c48078a76768b155b421b210c0761cd6a5d223f4d99f1eaa"`,
				CommonConfusions: []string{"Use the artifact's SHA-256 content digest, not a Git commit SHA (40 hex characters), a package version, or an attestation IID."},
			},
		},
		overrides:   []toolutil.InputSchemaOverride{toolutil.SchemaPatternOverride("subject_digest", subjectDigestPattern)},
		description: "List SLSA build provenance attestations for a project artifact by subject digest (Ultimate). Returns: each attestation's id, iid, project_id, build_id, status, predicate_kind, predicate_type, subject_digest, download_url, and created/updated/expire timestamps, with pagination metadata. See also: gitlab_download_attestation, gitlab_package_list, gitlab_project_get.",
	},
	"gitlab_download_attestation": {
		usage: "Download the raw in-toto attestation bundle for a single attestation by its project-scoped IID. Use this after attestation.list identifies the attestation you want to verify. The response carries the base64-encoded bundle content and its byte size. Requires an Ultimate license, and the slsa_provenance_statement feature flag enabled for the project, which it is not by default.",
		aliases: []string{
			"download build attestation",
			"download slsa provenance bundle",
			"fetch in-toto attestation",
			"get signed provenance content",
			"retrieve attestation bundle",
		},
		related: []string{"attestation.list", "package.list", "project.get"},
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:     "scope_project",
				ValueSource:      "Project ID or full namespace path that owns the attestation.",
				ExampleBinding:   `params.project_id:"my-org/platform"`,
				CommonConfusions: []string{"Use the project that owns the attestation, not the registry or group path."},
			},
			"attestation_iid": {
				SemanticRole:     "attestation_iid",
				ValueSource:      "Project-scoped attestation IID returned by attestation.list.",
				ExampleBinding:   "params.attestation_iid:1",
				CommonConfusions: []string{"attestation_iid is the per-project IID from the list action, not the global id field and not the artifact subject digest."},
			},
		},
		description: "Download the raw in-toto attestation bundle for one attestation by IID (Ultimate). Returns: the attestation_iid, the bundle size in bytes, and the base64-encoded content_base64 bundle payload. See also: gitlab_list_attestations, gitlab_package_list, gitlab_project_get.",
	},
	"gitlab_attestation_signing_certificate_list": {
		usage: "List the unexpired certificate authority certificates a project's attestations are signed with, one page at a time with page and per_page, to verify a downloaded attestation bundle against them. Served from GitLab 19.6 where the slsa_provenance_statement feature flag is enabled for the project.",
		aliases: []string{
			"list attestation signing certificates",
			"show provenance signing ca",
			"get certificates to verify attestations",
		},
		related: []string{"attestation.list", "attestation.download"},
		guidance: map[string]toolutil.ParameterGuidance{
			"project_id": {
				SemanticRole:   "scope_project",
				ValueSource:    "Project ID or full namespace path whose attestations are verified.",
				ExampleBinding: `params.project_id:"my-org/platform"`,
			},
		},
		description: "List the certificates a project's attestations are signed with (Ultimate). Returns: each certificate's id, PEM body, active flag and expiry, with pagination metadata. See also: gitlab_list_attestations, gitlab_download_attestation.",
	},
}
