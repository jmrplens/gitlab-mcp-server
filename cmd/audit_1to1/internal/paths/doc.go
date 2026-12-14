// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Package paths holds the 1:1 audit rule about the request an action actually
// issues (R-PATH).
//
// The surface rules all describe the surface: the fields we accept (R-INPUT),
// the fields we return (R-OUTPUT), the actions we register (R-ACTION) and the
// enum values we advertise (R-ENUM), with the discovery metadata we attach
// (R-META) among them until cmd/audit_discovery_completeness took it over.
// Every one of them compares what we publish against what
// the SDK and the API documentation offer, and not one of them looks at the
// request a handler builds. That is how nine registered tools shipped while
// being unable to work: a perfect input struct, a perfect output struct, a
// registered action, complete enums, and a request GitLab refuses.
//
// This rule reads the request instead. Its input is the inventory
// internal/testutil records and cmd/gen_request_inventory commits, which is the
// first honest answer to what this server sends GitLab, and it puts that
// inventory through seven checks.
//
// Four read the inventory as endpoints and parameter names, what the recording
// keeps of a request, and one reads the source. The last two read values,
// because names alone leave two whole classes of defect invisible: a field this
// server writes into every body whatever the caller asked for, and a path built
// out of a constant every fixture happens to agree with.
//
// # Has the path ever been observed
//
// An action whose owning package issued no request at all has never had its
// request seen by anything, which is exactly the state the broken documents
// were in. This is the gate. It is held at package grain because nothing on
// the wire names an action, so a package that recorded something covers every
// action it owns, and a package that recorded nothing is a finding against all
// of them.
//
// That grain is the check's limit and it is worth saying plainly, because the
// number it prints reads stronger than it is: an action counted as observed is
// one whose owning package issued some request, not one whose own request
// anybody has seen, however high the count. Summary.Grain says so beside the
// number, since the number is what gets quoted. As a regression guard it is
// real and as per-action assurance it is nothing.
//
// The layer that closes that gap is a live instance, and it is here now as a
// report beside the gate. An end-to-end run has the one thing the unit
// recording lacks: the harness stamps a trace id into each MCP call, the
// server's span carries it back with the route the dispatcher actually chose,
// and every GitLab request the handler made is a child of that span. One trace
// is one call is one action. [E2EObservation] reads the dispatch lines of such
// a run when one is offered (-e2e-calls, the shards a Docker session left
// behind) and says which actions were themselves seen issuing a request and
// which ran and issued nothing.
//
// It reports and never gates, for two reasons that are both about what a
// missing record means. The shards are a byproduct of a run CI does not
// schedule and never commits, so an absent record is the ordinary case and
// failing on it would fail every push. And the counts are floors: the spans
// travel through a batching processor that drops silently when its queue
// overflows, so a trace whose client spans were dropped reads as an action
// that issued nothing. A positive claim here is therefore solid and a negative
// one is a lead. A directory named and not readable is not absence, and fails
// the run.
//
// An action whose declared owner names no package at all is a finding of its
// own rather than a curiosity. Nothing in the catalog validates that an owner
// is a package, so such an action used to be classified unmapped, which was
// gated by nothing and dropped from the -gaps-only report: it could be neither
// counted nor seen. It is counted now. The owner "tools" is the exception the
// catalog itself defines, for the orchestration package rather than a domain
// under it, and it resolves to internal/tools, which records requests of its
// own.
//
// What no version of this can catch is an owner that names a real package and
// the wrong one, because the recording joins on that name and nothing else.
//
// A package may nevertheless be silent for a reason: it may declare specs
// whose handlers live in other packages, so that its requests are recorded
// under the packages that made them. Such a package is held to a declaration
// with a reason, the way -scope=sdk holds a client-go service to one, and a
// declaration that no longer describes the tree is itself a finding. No
// package is declared today. internal/tools/adminspecs was the one entry, for
// exactly that reason, until each of its 92 admin actions was given the domain
// package its route names as its owner; naming the owner where the handler
// lives is the better answer, because a declaration only excuses a join that
// cannot be made while an owner that is true makes it.
//
// # Does the document validate
//
// Every raw GraphQL document in the source, judged against the pinned schema.
// The reading and the judging are cmd/internal/graphqldocs's, shared with the
// standalone gate cmd/audit_graphql_documents, so there is one answer to
// whether a document is one GitLab would refuse.
//
// This check judges the document and never the values sent with it, and the
// two halves of that family are worth keeping straight because neither
// substitutes for the other. Of the nine tools that shipped unable to work,
// four sent a document the schema refuses and this is what catches them; the
// other five sent a document the schema accepts carrying a value GitLab does
// not have, an enum miscased or a filter typed as a string, and what catches
// those is the validating transport in internal/testutil, which validates the
// variables with the document every time a test drives one. That check lives
// under every unit test and belongs to whoever keeps NewTestClient wrapping
// the handler it is given: removing that wrapper would remove half the
// coverage of this defect family, silently, which is why
// TestNewTestClient_Recording_WritesTheRequestTheClientMade and its GraphQL
// counterpart exist there.
//
// Until recently the question was asked only of the documents this repository
// writes, which left half the server's GraphQL surface unjudged: client-go
// builds another 42 inside its own module, for the achievement, work item,
// saved view, security attribute, security category, scan profile, target
// branch rule and Terraform state services, and each of them reaches GitLab
// through this server. [SDKGraphQLCheck] reads them out of the module source
// the typed shape comparison already resolves a directory for, and puts them
// to the same pinned schema.
//
// Six of the 42 are written with holes in them: client-go writes the work item
// documents as text/template shells and the Terraform state queries as printf
// format strings, so what the type checker folds carries a placeholder where a
// value belongs. The collector renders five of them, wherever the call that
// fills a shell settles its text, and those are judged as their rendering and
// listed apart (rendered_documents). The work item list stays a shell, since
// its template set is built when a function runs, from the fields and the
// filters a caller passes, and it is counted apart with that reason rather
// than refused (template_documents): no schema can judge a shell, and a
// refusal list with permanent entries in it is a list a reader learns to skip.
//
// That section reports and never gates, for a reason unlike the usual one: the
// pin is what GitLab serves, so a refusal there is real. What it is not is
// something this repository can fix — the answer is an upstream merge request
// and a version bump — and that is not a state to fail a build on. It also
// keeps this gate's verdict a statement about this repository's own tree,
// which is what everything else it fails on is.
//
// # Does the endpoint exist
//
// Each recorded REST endpoint against GitLab's own API documentation, read
// from a committed oracle ([DocEndpoints]) that [BuildDocEndpoints] writes from
// doc/api at the tag of the live record's release. It runs when
// -check-endpoints asks for it, which every gate does, and it gates: an
// endpoint neither the oracle nor a declaration in endpoint_declarations.go
// accounts for fails the run, which is what the issue behind this dimension
// asked for. The declarations are what make that safe, since the oracle is
// prose and a handful of endpoints GitLab serves are written down in a way no
// comparison can match; [EndpointCheck] has the categories and the reasons.
//
// # Does GitLab say it sends what we publish
//
// The one check here whose oracle is GitLab itself: the record a booted GitLab
// produced, pinned by cmd/gen_api_live. It reports, and gates only on the
// package grain of its reverse question, a field sent that no declaration
// answers ([SentCheck]), and it asks its question at two grains, both
// published so a reader can compare them.
//
// One record answers both halves of it, which is why a finding can always say
// when GitLab sends a field. The two records this replaced could not: a
// generated document said what an endpoint returned and a scan of the Grape
// source said what gated each field, so a response could name an entity the
// scan had never read.
//
// The package grain unions the responses of every endpoint a package was
// recorded calling and holds each of that package's top-level output types
// against the union. It is exact for a package with one endpoint and weaker as
// the package grows, which is the honest shape available while the inventory
// records a package and never an action. What it finds is counted as
// summary.unpublished_fields, and most of it is not phantoms: our own wrappers
// around a JSON array, our own answers to a 204 and to a not-found, and an
// endpoint the document gives no schema for sitting in a package where another
// endpoint has one.
//
// The type grain asks only about the endpoints a type actually models, along a
// chain in which every link already existed. A converter pairs an output type
// with a client-go struct, which is what structs.CollectOutputPairings reads
// out of the same pass the field diff runs over; client-go's service methods
// say which endpoints answer with that struct, which readSDKRoutes cuts from
// cmd/internal/sdkroutes, the one reader of the request each client-go method
// sends, following a method into the helpers it delegates to with the
// constants it hands them, so a collection a helper is told survives in the
// route; and the document says what those endpoints send. Nothing in it
// consults the inventory, which is the point: the inventory cannot be
// sharpened, because it records a package by construction.
// The summary counts the types it compares (typed_types_compared), the fields
// it reports (typed_unpublished_fields) and the three kinds of type it skips:
// those no converter pairs (typed_types_without_pairing), those whose struct
// no method answers with (typed_types_without_route), and those whose
// endpoints the document describes no response for
// (typed_types_without_schema). The figures move with every release the record
// is taken from, so they are read off a run of go run ./cmd/audit_1to1/
// -scope=paths rather than written here. mrapprovals.ConfigOutput,
// the first confirmed phantom this repository found, is the case the join was
// built against: its old shape produces exactly the twenty findings the fix
// removed. It also shows where the record stops: the same twenty keys are
// what every Enterprise build answers the route with, through a helper
// override the route's annotation does not reflect, so its current shape
// publishes them with their presence and answers each finding with a
// declaration naming that override.
//
// A converter is not the only way an output type is filled. The compact
// projections of an entity, a milestone's issue rows, a resource group's job
// queue, the group's project list, are built in a composite literal inside the
// handler, or in a helper it calls, with each field read off the client-go
// struct the handler ranged over, and no converter names the pairing.
// structs.CollectProjections reads those literals: the struct most of the
// literal's fields are read off, taking the receiver of the outermost field
// selection so that `mr.Author.Username` is read off the author, and the
// service methods answering with that struct that the function holding the
// literal references, or failing that the functions of the package calling it,
// up to three calls up. Such a type is judged against the endpoints of those
// methods alone, which readSDKMethodRoutes cuts per method from the same
// reader, because a compact row is filled from one endpoint and a finding
// about it has to name that endpoint rather than every endpoint answering with
// the struct; one whose method was not found is judged against its struct's
// endpoints, as a converter pairing would be. A type a converter pairs keeps
// its converter's endpoints.
// The types compared this way are named in shapes.typed.projections and counted
// in typed_types_compared_through_projection. The wrapper around a paired
// payload (`{issues: []IssueItem, pagination}`, or a struct that publishes
// nothing of its own and embeds its payload, `{PlanLimitItem}`) is this
// server's packaging and is judged under the payload's name, so once every
// payload has been compared it is listed in shapes.typed.envelopes and counted
// in typed_envelopes_judged_through_payload rather than among the types without
// a pairing. A payload can be paired and still be skipped, for want of a route
// or of a response schema, and the packaging around it is then counted in that
// payload's skip, since the response was judged no more than the payload was.
//
// It asks the same question one level down, since schema version 2 of the
// record carries the properties of each object a response nests. A nested
// output type is held against the properties the document gives the response
// property it sits under, and only when the document describes an object there
// at all (typed_nested_types_compared, typed_nested_unpublished_fields). The
// reticence is what makes that level usable, since it is the level whose first,
// unguarded attempt produced 1418 findings. Every compared type is read that
// way, the payload of an envelope included: the walk used to record what a
// top-level type nests and nothing else, and a payload is named by its
// envelope, so 184 of the 252 compared types, the merge request a list wraps
// among them, were never held one level down. The reverse is asked at that
// level too (shapes.typed.nested_unsurfaced): a key the object under a
// property sends that the nested type there does not publish, read on the
// entity rendering the object and with whether the client-go struct under the
// same key carries it (typed_nested_unsurfaced_fields,
// typed_nested_unsurfaced_declared, typed_nested_unsurfaced_not_in_sdk). A
// declaration in either table answers a nested finding only when it names
// the property in Under, and one naming none answers the top level alone.
// typed_undeclared_fields spans both
// levels: it counts every finding at this grain no declaration answers, and
// adjudicating one means reading its page first.
//
// A finding at type grain can be answered rather than fixed, because the oracle
// is generated and is not always complete, and because some published fields
// are this server's own. shape_declarations.go is where such a finding is
// written down, on the terms every other declaration table here works on: a
// declaration that stops matching is itself a finding. Each entry meets one
// evidence bar, which is GitLab's documentation page printing the response
// that carries the field, GitLab's handler presenting the entity that exposes
// it, or, for a field this server fills itself, the code here that fills it,
// and falls under one of five categories:
//
//   - record-does-not-model-the-response: the endpoint renders a bare hash, so
//     the record carries some other response for it, or none of the right
//     shape (the add-a-member POST /invitations).
//   - this-server-shapes-what-gitlab-sends-flat: a name this server publishes
//     for values GitLab sends under names of its own (the Geo replicable
//     matrix, and the label objects client-go re-keys into label_details).
//   - route-annotation-names-another-entity-than-the-handler-presents: the
//     route's desc annotates one entity and its present call renders another,
//     so the join reads the wrong one (the billable members, an
//     administrator's view of a user, the project pipeline list, the group
//     Datadog integration, a merge request's context commits).
//   - this-server-derives-the-value-from-what-gitlab-sends: a field this
//     server computes, which no entity can carry (an event's target_url).
//   - shared-type-field-only-another-package-fills: a field of a type shared
//     with another package whose routes alone fill it, absent from every
//     response of this package (label_details on the deployment merge
//     request list).
//
// The Orbit output types are asked both questions against another oracle,
// because this record says little about them: the booted instance the live
// record comes from configures no Orbit service, which a self-managed GitLab
// needs before it serves Orbit, and of its routes the record of 19.6 gives a
// response entity to four alone (GET /orbit/grep, POST /orbit/context, GET
// /orbit/skills and /orbit/skills/:name), which the package grain judges the
// package's outputs against, while the type grain skipped the outputs the
// read actions answer with. [OrbitCheck] reads docs/development/orbit-responses.json, a
// recording cmd/gen_orbit_record makes through the handlers against
// GitLab.com, whose every call names the output type its handler returned, and
// walks that type to every depth against the recorded key tree. The recording
// keeps the JSON kind of every value too, which no other record here does, so
// a third question is asked of it, element by element down a list, in two
// halves (see [typeSource.kinds]). The decoder half holds the client-go struct
// a converter fills the output type from, which is what the handler decodes
// GitLab's answer into and so what fails at run time, to whether it decodes
// each kind the answers carried at a key it declares. The published half holds
// the output type to whether it carries each kind as it came to the caller,
// with a null carried only as a null or as the key left out. Its findings are
// answered in orbit_declarations.go, keyed by the path under the output and
// the question, under three categories of their own: a key GitLab never sends
// where client-go puts it, a key sent only under a condition the recording did
// not meet, and a body carried whole.
//
// # Does a list say where it ends
//
// R-PAGE, and the reason it is a rule of this package rather than a scope of its
// own: it needs exactly the three inputs this one already reads in a single
// pass, and it asks about a part of GitLab's answer that is in no entity.
//
// Pagination arrives in headers. An offset page comes with X-Page, X-Next-Page,
// X-Per-Page, X-Total and X-Total-Pages; a keyset page comes with a Link. So
// every rule that compares a published field against client-go's struct, the
// documentation or the entity record is looking in the one place the answer is
// not, and all six of them were green on internal/tools/impersonationtokens,
// which returns a bare array of tokens while GitLab serves twenty at a time. A
// caller cannot tell it has one page and cannot ask for the next.
//
// The oracle is the live record. For offset pagination it is the params: 312 of
// its 2192 mounted routes declare page beside per_page at 19.5.0-ee. That is a
// far stronger statement than a guess from an endpoint's name, and it is
// available because the record asks the router rather than reading prose. For
// keyset pagination the params cannot say, since GitLab reads pagination=keyset
// without declaring it, and the oracle is the keyset field of the record's
// schema 5, the 53 routes whose code reaches a keyset paginator.
//
// An action is judged when its output is a collection envelope, which is exactly
// one content field that is a list of objects, with this server's own framing
// taken out first. That strictness is where "the route declares the params but
// the action reads a single object" is answered: a project carrying
// shared_with_groups is a single-object read, and admitting it would have turned
// 24 findings into 79.
//
// The join from an action to an endpoint is the package, for the same reason the
// observation check's is, and it costs the same way: of the 24 findings, 14 name
// an action whose own route declares per_page and 10 matched a sibling's
// endpoint. Those 10 are written down in pagination_declarations.go with the
// route the record holds for each, on the terms every declaration table here
// works on. It reports and does not gate, since a finding is a surface change;
// its declaration table gates, since a claim that has stopped being true is not
// a candidate. See [PaginationCheck].
//
// The params are what a route declares, which is not always what its handler
// does, and that difference is invisible to this rule. GitLab's paginator reads
// page and per_page from the request whether or not the route declares them,
// so a handler that ends in paginate(...) answers one page of a longer list
// from a route the record shows taking neither. Four of the ten declarations
// were that case (an issue's participants, a merge request's participants,
// reviewers and pipelines), and so was a fifth list the rule never asked about
// because its package records no route declaring per_page (a merge request's
// context commits). Reading the rest of the not-asked-about lists against
// their handlers found a sixth, a digest's attestations, whose handler pages
// although GitLab keeps a digest unique per project and predicate kind, so the
// list holds at most two and never lost a row. All six page now. A declaration
// in the endpoint-declares-no-page category has to cite the handler's body as
// well as the record, and that is an obligation on its author rather than a
// check: nothing in R-PAGE reads GitLab's source, so the rule holds a
// declaration to the record alone (issue 1024).
//
// The same reading found the class over GraphQL, where the params say nothing
// at all: admin.terraform_state_list was answered from client-go's document
// for a project's terraformStates connection, which asks for no first, no
// after and no pageInfo, and GitLab caps every connection at 100 nodes
// (the default_max_page_size its GitlabSchema class sets), so a project with
// more than 100 states was answered with the first 100 as the whole list. No
// rule here sees it, since R-PAGE joins REST routes only. Issue 1024 did not
// fix it and issue 1341 did: the list sends a document of its own, taking
// first and after and publishing the connection's count and the forward half
// of pageInfo, until client-go's List pages.
//
// A keyset page says where it ends in a next link, so the rule asks a list
// GitLab can page by keyset other questions (issue 1165), at the action's own
// grain, since the request record the handlers were derived into names the
// routes each action sends: whether page_token is offered where a route can be
// paged by keyset and only there, whether a list on such a route offers it,
// and whether an action that offers it publishes the next_page_token its next
// page is asked with and was recorded sending a route its cursor. A route the
// record marks and GitLab serves this server no followable keyset page on, a
// helper whose keyset branch only a signed-out caller reaches or a model
// paginate_with_strategies answers 405 for, is declared in
// pagination_declarations.go with what GitLab's handler does. See
// [KeysetPagination].
//
// # Is a param sent that the caller never asked to send
//
// The first of the two checks that read values rather than names, and the
// reason both exist: the recorder writes down that a body carried
// package_name_pattern and nothing about what was in it, so a field this server
// sends as null on every call reads exactly like a field a caller filled in.
//
// client-go's option structs say which keys encoding/json writes whatever the
// handler set, and the live record says which params GitLab declares optional
// on the route receiving them. A key written unconditionally whose param GitLab
// requires anyway is correct; one whose param GitLab lets a caller leave out is
// a value nobody can decline to send. A package is held to the option structs
// of the client-go methods its handlers call, read from the action request
// record, so a route two methods reach with different structs charges each
// package with its own (issue 1104). On the pinned record that separates 11
// findings from 35 always-sent fields GitLab requires (and 2 whose route
// declares nothing about them) with no declaration table doing any of the
// work, and the 11 include the case it was built against:
// package.protection_rule_update sends "package_name_pattern": null on a PATCH
// where GitLab marks it optional, while the POST beside it requires the same
// field and is right to send it always.
//
// Whether GitLab minds a null in a given position is per endpoint, which is one
// of the reasons this reports rather than gates; the other is that the tag
// belongs to client-go, so almost every fix is an upstream merge request and
// failing a build on somebody else's struct tag is the shape the SDK GraphQL
// section already declined. See [AlwaysSentCheck].
//
// # Was the path ever built out of anything but the fixture
//
// The other value check, and the one that had to be paid for in the recorder.
// Templating /projects/1/issues into /projects/:project_id/issues is what makes
// a row an endpoint, and it is also what hides a hard-coded identifier: with
// one fixture value, a handler that reads the caller's project and one with the
// fixture's id written into it produce the same row. Several handlers were in
// the second state and every one of them was found by hand.
//
// The recorder therefore counts, per row and per placeholder, how many distinct
// raw values it templated away, and this reads that count back. A placeholder
// seen with exactly one value is a lead, never a verdict: a fixture that makes
// one project and drives forty endpoints against it produces forty innocent
// ones. It reports, it will keep reporting, and what would make it gateable is
// fixtures that vary their identifiers wherever they can, which is a change to
// hundreds of tests rather than to this rule. See [IdentifierCheck].
//
// # Where the report goes
//
// Into this scope's own JSON, not into the merged backlog, for the reason
// -scope=sdk stays out of it: the merged backlog accumulates candidates a
// human adjudicates per package, and this scope gates. Adding a fifth stream to
// the merge would also change the shape of plan/1to1-backlog.json for the
// tooling that already reads it, in exchange for entries that are empty
// whenever the gate passes.
//
// # What none of it can do
//
// It checks that the request is well formed and that the endpoint is
// documented. It cannot check that GitLab answers it the way our output struct
// expects, because only a real GitLab can. The three layers stack: the schema
// and the inventory catch a request that cannot work, a real instance catches a
// response we misread, and the other five rules keep catching the surface we
// failed to expose.
//
// Two more limits, both deliberate and neither obvious.
//
// The inventory records which parameter names an endpoint was sent and never
// which of them were sent together, so a combination of optional inputs that
// GitLab refuses is invisible here. gitlab_get_catalog_resource was in that
// state: id and full_path are both optional, both were published, GitLab
// accepts exactly one, and nothing sent both because no test did. The answer
// to that class is a handler that refuses the combination and a schema that
// says so, which is where the fix went, rather than an inventory of every
// combination the tests happen to use: a combination is a property of the
// fixtures, and a file that recorded them would be read as a contract.
//
// The issue that asked for this dimension also asked for the mock to refuse a
// request whose path is not in the committed inventory, and that is not built.
// It was declined while the inventory had never been read by anybody, on the
// grounds that a baseline nobody has checked is not one to gate against; the
// inventory has since been read and corrected, so the objection is spent and
// the reason it is still not here is only that an allow-list of paths fails
// every new test before its endpoint is committed, which is the deadlock the
// observation check already had to be taught to avoid.
package paths
