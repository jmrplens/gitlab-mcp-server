// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

package main

// step is one gate of the suite: the label it is printed under and the
// command line that runs it, its program first.
type step struct {
	label string
	argv  []string
}

// settings is what the Makefile hands the steps: the make to run a target
// with, the build tags and packages of the Go steps, and the arguments of the
// Markdown escaping gate.
type settings struct {
	make       string
	tags       string
	packages   []string
	mdEscaping []string
}

// analysisSteps is the suite in the order `make analyze` runs it. A step is
// named elsewhere by its position ("step 23 of make analyze"), so a new step
// goes at the end, or every such mention moves with it.
func analysisSteps(s settings) []step {
	goRun := func(pkg string, args ...string) []string {
		return append([]string{"go", "run", pkg}, args...)
	}
	makeTargets := func(targets ...string) []string {
		return append([]string{s.make, "--no-print-directory"}, targets...)
	}
	withPackages := func(argv ...string) []string {
		return append(argv, s.packages...)
	}
	return []step{
		{"golangci-lint config verify", []string{"golangci-lint", "config", "verify"}},
		{"golangci-lint fmt", []string{"golangci-lint", "fmt", "--diff"}},
		{"golangci-lint run", withPackages("golangci-lint", "run", "--build-tags", s.tags)},
		{"constants nothing reads", goRun("./cmd/audit_dead_consts/", "-check")},
		{"govulncheck", withPackages("govulncheck", "-tags", s.tags)},
		{"markdownlint", []string{"npx", "markdownlint-cli2", "**/*.{md,mdx}", "#plan", "#node_modules"}},
		{"test-goroutine aborts", goRun("./cmd/audit_test_goroutines", "--check")},
		{"case loops without subtests", goRun("./cmd/audit_test_subtests", "--check")},
		{"supply-chain policy", goRun("./cmd/audit_supply_chain")},
		{"Markdown escaping", append(goRun("./cmd/audit_md_escaping", "--check"), s.mdEscaping...)},
		{"published action IDs", goRun("./cmd/audit_action_ids/", "-check", "-json=")},
		{"pinned GraphQL schemas, gitlab.com's and the release's", makeTargets("check-graphql-schema")},
		{"GraphQL documents", goRun("./cmd/audit_graphql_documents/")},
		{"request paths (R-PATH)", goRun("./cmd/audit_1to1/", "-scope=paths", "-check-endpoints", "-gaps-only")},
		{"meta descriptions", goRun("./cmd/audit_meta_descriptions/", "-check")},
		{"pinned live GitLab record", goRun("./cmd/gen_api_live/", "-check")},
		{"GraphQL response shapes, ours and client-go's", makeTargets("check-graphql-shapes", "check-graphql-sdk-shapes")},
		{"catalog-first invariants", goRun("./cmd/audit_catalog_first/")},
		{"e2e coverage (static)", goRun("./cmd/audit_e2e_coverage/", "-static")},
		{"e2e coverage record", goRun("./cmd/audit_e2e_coverage/", "-check-record", "-check-record-page")},
		{"MCP tool surface quality", goRun("./cmd/audit_surface_quality/", "-check")},
		{"SDK calls carry the caller's context", goRun("./cmd/audit_sdk_context/", "-check")},
		{"tenant policy declared once", goRun("./cmd/audit_tenancy/", "-check")},
		{"recorded Orbit answers", goRun("./cmd/gen_orbit_record/", "-check")},
		{"release binaries at module grain", goRun("./cmd/audit_binary_vulns/")},
		{"fine-grained derivation", makeTargets("check-action-grants-derivation")},
		{"fine-grained permissions per action", makeTargets("check-action-grants")},
		{"fine-grained grants (R-GRANT)", goRun("./cmd/audit_1to1/", "-scope=grants", "-gaps-only")},
		{"parameter requiredness (R-REQUIRED)", goRun("./cmd/audit_1to1/", "-scope=required", "-gaps-only")},
		{"every param of the routes reached sent or declared (R-PARAM)", goRun("./cmd/audit_1to1/", "-scope=params", "-gaps-only")},
		{"routes the live record mounts (R-ROUTE)", goRun("./cmd/audit_1to1/", "-scope=routes", "-gaps-only")},
		{"httptest servers closed while their address is used", goRun("./cmd/audit_test_closed_servers/", "-check")},
		{"Go doc comments", goRun("./cmd/godoc_tool/", "audit", "--fail-on-findings")},
		{"copyright and license headers", goRun("./cmd/audit_file_headers/")},
		{"person-facing text from the catalog", goRun("./cmd/audit_i18n/", "-check")},
		{"the OpenVEX document against the dependency set", withPackages(goRun("./cmd/audit_vex/", "-tags", s.tags)...)},
		{"SDK parity at the pinned client-go", goRun("./cmd/audit_1to1/", "-scope=sdk", "-gaps-only")},
		{"enum values, client-go's and the routes' (R-ENUM)", makeTargets("audit-1to1-enums", "audit-1to1-enum-routes")},
		{"report-only 1:1 findings against the committed baseline", goRun("./cmd/audit_1to1/", "-check-baseline")},
		{"discovery metadata (META-001)", goRun("./cmd/audit_discovery_completeness/", "-gaps-only", "-check")},
	}
}
