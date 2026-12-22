// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command audit_e2e_coverage is the one command that says what the end-to-end
// suite covers.
//
// # What it reads
//
// The suite records what it did while it runs, through
// internal/testutil/e2ecalls: one run line per test package, one session line
// per server configuration, one call line per MCP request a test made, one
// dispatch line per server span that named the tool or the action it ran, and
// one skip line per skipped test. This command reads those shards (-calls),
// joins each dispatch to its call on the trace id, optionally joins the go
// test -json stream gotestsum wrote (-results), and compares what happened
// with what the runtime served.
//
// # What a runtime is
//
// A runtime is an edition and a tier: community/free, enterprise/ultimate,
// enterprise/free for an EE image with no license. Every shard under one
// directory is read as one runtime, named by its run lines, because no other
// line carries the runtime and a directory is what a Docker target writes. A
// parent directory whose children each hold shards is read as one runtime per
// child, so dist/e2e-calls with a ce and an ee run under it is compared as two.
// The catalog a runtime serves is built the way the server builds it, at that
// tier, with the diagnostics group and the standalone actions included.
//
// # What a cell is
//
// Every runtime x surface x mode x action gets exactly one state, judged from
// the calls that named the action and the tests they belong to: asserted when
// a passing test asked for it, expected it to work, the server said it ran
// exactly that action and it did; then the shallower credits (sweep-only,
// error-path-only, refused-only, preview-only, cleanup-only), then the states
// that say why there is no credit (unasserted, unservable, skipped, failed,
// absent). Levels summarize the default mode: L1 is asserted on any surface,
// L2 on the default dynamic surface, L3 on all three.
//
// The capabilities beside the tools are classified on the same states, each
// counted at the grain its content varies along, which capabilityGrains
// states once for the fold and for the page. Resources (by template), prompts,
// completions (by reference and argument) and subscriptions (by kind, and on
// the full surface only) get one cell per item per capability surface: the
// server registers them from the capability surface and the operator's
// exclusions alone, so a cell per tool surface or mode would be one nothing
// could fill differently from its twin. The tool manifest, gitlab://tools and
// gitlab://tools/{id}, is a kind of its own, tool_manifest, with one cell per
// surface x mode x capability surface, because it lists what the session's
// surface registered after the read-only and safe passes; the resources
// package names the pair, so a rename there reaches the fold. The elicitation
// flows and the protective modes stay at surface x mode, reached as they are
// through the actions a surface serves in a mode. Each capability surface's
// row in the report (capability_surfaces) is the denominator of its cells:
// the session rows cannot be, since they fold both capability surfaces into
// one row per shape.
//
// The completion half of that denominator is the session line's completions
// list. The harness writes it from every argument of every prompt and every
// variable of every template a session listed, as "<prompt> <argument>" and
// "<template> <variable>", through the one function its completion verb
// spells a call's target with, so a call and the reference it is counted
// against cannot disagree. On the minimal surface that is one reference, the
// id of gitlab://tools/{id}, which the completion handler answers with an
// empty list and no error on every tool surface, so it is servable there and
// a call to it is credited like any other; it stays a completion rather than
// a tool_manifest cell, since nothing in the answer depends on the surface.
//
// # What a session row says
//
// Each surface x mode row carries dispatch_observed, and it says whether the
// server's own telemetry reached the harness for every session of the shape
// that asked it something: a session is observed once the server's span of
// any one of its traced calls arrived, of whatever method, a resource read,
// a prompt or a completion as much as a tool call. A session that made no
// traced call is idle, and is named apart (diagnostics.idle_sessions) rather
// than holding its row false, since it issued no trace a span could answer; a
// session started only to compare what it lists at a pinned tier is the usual
// case. The row counts its idle sessions (idle_sessions), and a row whose
// sessions were all idle reads false, since nothing about its telemetry was
// seen; its idle count equal to its session count says why. The flag decides
// no credit. A resource read, a prompt and a completion are credited on their
// answer, and a tool call on the action its own span named, joined on the
// trace id; a tool call whose span never came is unobserved on its own terms,
// whatever its row says.
//
// A session on a fine-grained personal access token is kept out of all of
// that (issue 952). It is listed a narrower surface on purpose and refused
// where its grant does not reach, so its lines, which say credential
// fine-grained, are counted in a section of their own (fine_grained.go):
// per surface x mode x action, with every refusal under the reason the
// server gave it.
//
// # The gates
//
// -check fails when an expected runtime left no run line, when no test call
// was recorded, when a package refused to run, when a package ran under a
// -run filter (a partial run is not a coverage claim about the rest), when
// the asserted count falls below the floor exemptions.go records, and when
// the actions a fine-grained session saw run, or saw refused for its
// credential, fall below the floors recorded for them. -baseline compares two shard
// directories and fails on any runtime x surface x mode x action x credit the
// old suite reached in a passing test and the new one does not. The credits
// order themselves: a cleanup credit is met by the same cell as cleanup, sweep
// or asserted, and a sweep credit by sweep or asserted, since each of those
// says the action ran and answered at least as firmly as the one it stands
// in for. It compares the action cells alone, so the grain the capability
// cells are counted at has no bearing on it, and neither does what a session
// line means: a baseline is read through e2ecalls.ReadShardsForCalls, which
// accepts the old suite's schema 1 shards, recorded once and never again, and
// drops their session lines instead of folding them under schema 2's
// reading, where -calls refuses such a shard outright. A baseline whose
// shards carry no verdicts, which is how the old suite's recorder wrote them,
// is joined with the gotestsum stream at <directory>.results.json beside it,
// and refused when there is none, or when
// the stream judges none or not all of the tests the calls name, rather than
// compared against nothing. -port-map
// reads the "// Replaces:" lines of the new suite against every Test function
// of the old one, with declared drops for the tests nothing replaces. An old
// test whose file has already been deleted stays on the map through the
// retired list in portmap.go, held to the same rule, since a deleted file
// declares nothing and the lines that replaced it would otherwise read as
// naming a test that never existed.
//
// # The committed record
//
// Everything above describes one run and is written into the gitignored
// dist/, so nothing on main can say what the suite covers. -record commits an
// allowlist of the report to docs/development/e2e-coverage.json, one entry per
// Docker target (ce, ee): the runtime, the run rows with their commit, GitLab
// version and fixture profile, the session rows, the capability surface rows,
// the summary, and the three level lists, which are what make the record an
// answer to which actions
// rather than only to how many. The per-action cells stay out, being a
// thousand rows per runtime that no reviewer would read, and the shard
// directory stays out for being a path on the machine that ran the suite. The
// entry's date is read off the run IDs' own timestamps, not the writing
// clock, so rebuilding the file from old shards does not reset the window.
// The write insists on -calls, on -results and on a -static scan that actually
// ran -- the flag is not enough, since a scan that could not load the packages
// or found no test/e2e/gitlab contributes nothing -- because without all three
// the classification frozen would be a more generous one than the gates judge
// by. Two runtimes of one invocation settling to one key are refused rather
// than folded: a key is an edition and a tier, so a developer's own unlicensed
// instance is indistinguishable from the Docker ce one and would replace it
// silently.
//
// -render-record redraws docs/development/testing/e2e-coverage.md from the
// committed record, which is why that half is a member of make update-all and
// the measurement is not. -check-record is the offline gate over the document:
// the schema, the runtime set, the levels against the lists beside them and
// against each other, the floors -check applies, and the staleness window,
// whose last fortnight is a note rather than a finding so the deadline is
// visible before it stops the repository. -check-record-page is the other
// half, the committed page against a fresh rendering; it is a separate flag
// because it is the only half the source tree can move, which makes it a
// freshness gate CI defers below a stack's tip while the judgments above hold
// on every layer. A catalog that has moved under the record is reported and
// does not fail, since -static already fails on the same rename from the
// scenario's side; so is an entry measured on a revision that is not an
// ancestor of HEAD, and only when git can resolve that revision at all, since
// a shallow CI checkout knows none of them; and so is an entry recorded before
// the capability grain, which carries no capability surface rows and whose
// histograms count every capability item once per surface x mode. The schema
// version did not move for those rows: they are optional, both versions of
// the command read a document holding them or not, and a refresh folds one
// runtime at a time, so the grain is a property of an entry.
//
// -static needs no GitLab and runs on push. It loads test/e2e/gitlab and
// test/e2e/internal with their tests under the e2e tag and, from the type
// checker's own record, collects every constant of the harness's ActionID
// type, helper parameters included: each must name a catalog action, none in
// common or ce may be above Free, and an ee test naming an Ultimate action
// declares Needs(Tier(Ultimate)). It lists the ID sites that are not
// constants, flags a harness result thrown away with a blank assignment, and
// lists the harness exports nothing uses. With the ratchet on, every catalog
// action needs an ID in a package that can run it or an entry in exemptions.go,
// and the unused exports fail too.
//
// # The skips of a complete run
//
// -check-skips reads the go test -json stream of one Docker run (-results)
// and fails on every test whose last run ended skipped that no entry of
// skip_declarations.go covers for that run's -runtime, ce or ee, and on every
// entry for that runtime no skip matched. An entry names the package, the test
// or a test whose every subtest it covers, a fragment the printed reason must
// contain, a category and a reason, so it excuses one skip for the reason it
// gives and for no other; a second entry for the same skip covers nothing and
// is stale like one whose skip went. The reason is read back out of the
// stream, the last message the test logged before the frame that reports the
// skip, because the stream holds every skip whatever called it while the
// harness's skip lines hold only the ones it was told about. A skip is the one
// verdict that says nothing about the server, so a run could pass while leaving
// out whatever it liked: the two complete runs of de1ab3b49 ended with eleven
// skipped tests in seven test functions on CE and ten in five on EE, and
// nothing read them (issue 1014). make test-e2e-ce and make test-e2e-ee apply
// it through the e2e orchestrator (test/e2e/internal/dockerrun), after the
// tests, and it decides the status only of a run whose tests passed.
//
// A complete run of a runtime with a scenario to run last, the CE throttle
// probe today, also names the stream of its final pass (-final-results): the
// pass the orchestrator makes after the main one, on the same stack and
// before the one teardown, which runs that scenario alone with its switch on.
// A runs-last entry excuses the main pass's skip of its scenario only when
// that stream records the scenario passed, so a final pass that failed it,
// skipped it or never ran fails the run, and so does any skip of the final
// pass itself.
//
// # The release a run tests
//
// -check-release holds the GitLab release a run is about to test
// (-gitlab-version, the version the instance answered) to the release the
// fine-grained action table compiled into the server was recorded from, by
// the rule in internal/testutil/e2erelease. A release in the table's
// major.minor, or the prerelease right after it, is where a fine-grained
// grant is judged, and one older than the table is a pin that runs in phase
// A; each prints one line on stdout and exits 0. A release newer than both
// would run every fine-grained session in phase A and let the scenarios that
// hold a grant pass without checking one, so it exits 1 with the steps that
// re-record the table, and a version that names no major.minor as GitLab
// writes one exits 2, since nothing can be said about it (issue 1155). The
// orchestrator applies it on every run, complete or not, once the instance
// answers its version and before go test; the harness refuses a self-hosted
// run by the same rule.
//
// A complete run (E2E_GATE_SKIPS=true) is asked about with -complete as well,
// and goes ahead on the table's own release alone: on an older release no
// grant is judged and on the prerelease right after it a grant decides the
// listing alone, so neither tests what a complete run says it tested. Both
// exit 1 then, naming the release found, the table's and the image that pins
// the table's, gitlab/gitlab-ce:<release>-ce.0 or gitlab/gitlab-ee:<release>-ee.0
// (issue 2144). -complete given to any other mode is a usage error.
package main
