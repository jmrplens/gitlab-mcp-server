// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package params is R-PARAM: every param a route this server reaches
// declares, held to whether anything here can send it.
//
// R-INPUT compares an input with the client-go struct it fills, and R-PATH
// compares what was sent with what GitLab answers, so a param GitLab declares
// on a route this server already calls and that client-go's option struct does
// not model was seen by neither: client-go cannot send it, so no input offers
// it, so no recorded request carries it. The params GitLab 19.5 added that
// client-go does not model are the case: they came from a review of the diff
// between two records, which no gate read.
//
// # What it reads
//
// Every input is committed or built from the tree:
//
//   - docs/development/action-requests.json, the REST routes each action
//     sends, the client-go methods each request goes through and the
//     functions that build the ones that go through none;
//   - docs/development/gitlab-api-live.json, each route's params as a booted
//     GitLab declares them;
//   - docs/development/request-inventory.json, the params the unit suite
//     recorded each route being sent, which covers what a request option adds
//     and what a handler builds by hand;
//   - client-go's option structs, through [sdkoptions], walked into every
//     client-go struct a field carries and read with the encoder the
//     request's constructor uses, and, for a raw request, the static type of
//     its options as the sdk scope's walk of the tool packages reads it;
//   - the input schema of every action, through actionids.Catalogs, a param
//     with brackets looked up as an input spells it (`not[author_id]` as
//     `not_author_id`, `custom_headers[key]` under `custom_headers`), and a
//     GitLab name an input fills from another field through the aliases
//     R-REQUIRED declares;
//   - the routes an action answers over GraphQL, as R-ROUTE classifies them,
//     and the GraphQL schema pinned for the live record's release.
//
// # How a param is judged
//
// Per route, over the union of every action that reaches it: a param is
// covered when a recorded request of the route carries it, and otherwise it
// is a finding of one of three classes. The inventory records the top-level
// keys of a body, so a recorded key covers a param nested under it only
// where an option struct the route's requests carry models that param
// (`approval_rules[id]` under a recorded `approval_rules` is unmodeled while
// EnvironmentApprovalRuleOptions has no field for it). `unmodeled` is one no option struct
// those actions' requests carry models and no input of theirs offers, which
// is work for client-go before it is work here; `not_offered` is one an
// option struct they already hand client-go models and no input offers,
// which this repository can offer today; and `offered_unrecorded` is one an
// input offers that no recorded request carries, a hint of a handler that
// drops it or of a test that never sends it. A param of a route one of whose
// requests carries options the walk cannot read (a free map, or a struct of
// the tool package's own that embeds no client-go struct) and that no input
// offers is `unjudged` rather than unmodeled. The redirect GitLab answers
// another route with, which the HTTP client follows, carries no options of
// the action's and leaves its route judged.
//
// A path param is not judged, nor an attribute Workhorse fills for an
// uploaded file (`file.sha256`). A required WorkhorseFile param on a route
// whose request carries no multipart form and whose option structs do not
// model it is covered as `workhorse_body`: Workhorse writes the whole body of
// such a request (repository commits and files, a generic package) to that
// file, and R-REQUIRED judges the fields a repository commit's or file's
// endpoint reads back out of it. A route whose client can upload a form still answers for its form field, so an
// upload that sends no field of the name stays a finding. A param that holds
// others (`custom_headers` and its `custom_headers[key]`) is covered when one
// of them is, and a container none of whose members is covered stands for them
// as one finding when they share its class.
//
// # What it gates
//
// A finding of any class no declaration answers (issue 1599). A `not_offered`
// one is a param this repository can offer today, so a client-go release that
// starts modeling one fails the gate until an input offers it or a declaration
// says why none does; an `unmodeled` one fails until an `upstream` declaration
// names the client-go gap, so a param GitLab adds to a reached route on a
// re-pin is a finding until it is listed; an `unjudged` one fails until an
// input offers it or a declaration says why none does; and an
// `offered_unrecorded` one, which no declaration answers, fails until a test
// sends it, its handler stops dropping it or its input field is withdrawn. It
// also gates the declaration table, which answers a finding with a category and a
// reason, and fails on a declaration that answers nothing, so an `upstream`
// one goes stale the day client-go models its param, and a
// `declared-not-applied` one stops answering a param once an input offers it.
// The table is the rows of declarations.go followed by one table per lot of
// issue 1599 (declarations_settings.go through declarations_content.go), so
// two lots never edit one file and the first row that answers a finding is
// the one it is answered by.
//
// # Categories
//
// `upstream` answers an `unmodeled` param alone. `map-input` answers a param a
// map input carries, `not_offered` or `unjudged`. Four answer a param no input
// offers, of any of the three classes that are not offered: a param GitLab
// declares and drops (`declared-not-applied`), a payload another service
// posts (`webhook-payload`), a credential other than the session's token
// (`other-credential`: the `job_token` of the artifact routes) and the old
// name of a param an input offers, whose reason names that twin
// (`deprecated-alias`: the `confidential` of a note's creation, renamed
// `internal` in GitLab 15.5; a note update's, which has no twin and which
// GitLab refuses to change, is `declared-not-applied`). No category answers an
// `offered_unrecorded` param: an input that offers it can send it, so its
// answer is a test that sends it, a handler that stops dropping it, or the
// field withdrawn, after which a declaration may answer it.
//
// # Params sent ahead of client-go
//
// `awaiting-client-go` answers no finding, since the param it names is sent:
// a handler adds it to client-go's own request with
// toolutil.SendUnmodeledParams, and the recorded request covers it. The sdk
// scope's walk lists every such call with the client-go method whose request
// carries it, and each param it can add is held, on every route that method
// reaches, to a row of this category, to the live record declaring it there,
// and to that method's own options not modeling it ([judgeWaits]). The day the
// pinned client-go models one, the gate says to set the field and to delete
// the call's key and the row; a row no handler sends, a call whose keys
// cannot be read, and the function used other than by calling it, fail it
// too.
//
// # Routes an action answers over GraphQL
//
// A route R-ROUTE calls covered-by-graphql, by a family row or by the
// COVERED_GRAPHQL decision of its client-go method, is one no action sends,
// so nothing above judges its params: the `comment` of a vulnerability's
// confirmation and the `internal` of a new epic note went unoffered with
// every gate green. Each param such a route declares is held to an input of
// the actions the row names, by its own name or through an alias of
// R-REQUIRED, and every other one is a finding until a declaration of
// graphql_declarations.go answers it (`over_graphql` in the report). A path
// param and a file's attribute are not judged, and a container is judged by
// its members. A declaration on the container answers all of them and says how
// many they are, so a param GitLab adds to one, or takes from it, fails the
// gate until somebody has read it.
//
// Each declaration says something that is looked up, so it goes stale when it
// stops being so: `offered-as` names the input field that carries the param,
// `rest-only` the GraphQL argument that would and that the release's pinned
// schema lacks, and `not-offered-yet` the argument that does, a gap of this
// server kept in view. A gap is closed as often under another name as under
// GitLab's, `features[notes][discussion_locked]` as discussion_locked, which
// the lookup by name does not find, so a `not-offered-yet` declaration also
// fails once an input of the route's actions has a field named after the end
// of the param, a container it sits under or the argument that carries it. A
// field named some other way is not seen. `declared-not-applied` is a param
// GitLab drops on the route or one that shapes or pages the REST answer alone,
// and names nothing. One that answers no finding, a param an input offers now
// included, is stale too.
//
// A param GitLab reads on a route without declaring it is in no record, so
// this scope cannot see it: R-REQUIRED declares the ones an action sends
// (`read-undeclared`).
//
// It reads the committed request record, so in CI it runs beside R-GRANT under
// the FRESHNESS deferral.
package params
