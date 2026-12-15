// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_orbit_record records what GitLab.com's Orbit routes answer and
// commits the key tree of each answer to docs/development/orbit-responses.json.
//
// The first six Orbit actions were outside every oracle the 1:1 audit reads:
// the booted instance the live API record comes from configures no Orbit
// service, which a self-managed GitLab needs before it serves Orbit, so the
// record has nothing to say about them, and GitLab's generated OpenAPI
// document gives their routes no response schema. A recorded answer is the
// one oracle that covers all six output types, so this command makes one,
// through the handlers themselves.
// The nine read actions issues 1209, 1586 and 1587 added are among its calls
// since issue 2019, so a recording reads every read-only Orbit action and none
// of the six mutations.
// It starts a recording proxy on the loopback interface, points a client of
// this repository's own at it, calls each Orbit handler with the inputs the
// record expects, and keeps what GitLab answered each request the handler
// built. The requests recorded are therefore the ones the server sends,
// parameter names included, and a handler that builds a request GitLab
// refuses fails the recording rather than recording a refusal.
//
// Only the shape is kept: every path an answer carried and the JSON kinds
// seen there, never a value, with a subtree whose keys are data (a JSON
// Schema document, the rows of a query, a component's metrics) kept as its
// root only. See
// [github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/orbitrecord].
//
// GITLAB_COM_TOKEN and ORBIT_FIXTURES_NAMESPACE are read from the environment
// and then from .env in the working directory, so make gen-orbit-record runs
// the command as one line from any shell (issue 2040); a .env that cannot be
// parsed stops the command before anything else, without showing the file.
//
// Recording needs GITLAB_COM_TOKEN and the network, and every request it makes
// of GitLab.com is a read, so it is run by hand or by make test-e2e-gitlab-com
// and never gates. It refuses to record over a fixture namespace the indexer
// has not reached, whose answers would lack the rows and counts the record
// holds the shape of. It compares what it recorded with the record committed
// at HEAD, read through git rather than from the file it has just replaced,
// and prints every key added, dropped or changed, and a query grammar
// GitLab.com published differently (the stamp of the GQL grammar and input
// schema the raw orbit.dsl answer carries, read into the record's source);
// the query it sends is GQL, the language GitLab.com reads since 2026-10-15.
// When the key tree or the grammar differs it still writes the new record and
// exits 1, and every later recording exits 1
// too until somebody has read the change and committed the record. A -dir
// outside the repository, a record HEAD does not hold yet, or a machine with
// no git leaves nothing to compare with, which the run says and passes. -check
// is the offline half and the gate: it holds the committed record to
// [github.com/jmrplens/gitlab-mcp-server/v3/cmd/internal/orbitrecord.Problems]
// and to the form this command writes, with no token and no network.
//
// Usage:
//
//	go run ./cmd/gen_orbit_record/                 # record (GITLAB_COM_TOKEN set)
//	go run ./cmd/gen_orbit_record/ -namespace acme # another fixture namespace
//	go run ./cmd/gen_orbit_record/ -check          # the offline gate
package main
