// Copyright (c) 2026 José M. Requena Plens
// SPDX-License-Identifier: MIT

// Command gen_api_live pins what a booted GitLab says its own REST API is.
//
// It boots a released gitlab-ee image, runs one Ruby script inside it through
// gitlab-rails runner, and writes the answer to
// docs/development/gitlab-api-live.json with provenance. Every audit then
// reads that record offline. The boot is a generator and never a gate: an
// audit that needed Docker could not run in CI or on a contributor's machine,
// which is the same division cmd/gen_graphql_schema already keeps.
//
// # Why a boot rather than a read
//
// The two records this replaced were both readings of text: the OpenAPI
// document GitLab generates from its Grape definitions, fetched, and the Grape
// source itself, scanned for the condition each field is sent under. Both were
// downstream of the object that decides what a request returns, and both lost
// the same thing, a name that is not written down. Both are gone.
//
// Measured against this record on GitLab 19.3.1-ee, with the static record's
// inheritance resolved: 551 of 582 entities agree exactly and 31 do not, and
// in those the instance has 1935 fields the scanner never saw. GeoSiteStatus
// is 606 against 26, ApplicationSetting 680 against 81, MemberRole 50 against
// 5. None of that is a parser bug. GeoSiteStatus exposes its fields by
// iterating a constant assembled from two method calls, so the source says
// "expose the loop variable" and the names exist only after the class loads.
//
// The same holds for conditions. The instance carries 914 where the scan finds
// 388, and every one of them is recorded as what it tests: 873 block
// conditions with their text read back from the image, 32 symbol conditions
// with the option they name, and 9 hash conditions with their data. And for the
// licensed feature table, where the scan's own source concedes it cannot read
// the lists the table builds by concatenation.
//
// Until schema version 3 the 41 hash and symbol conditions arrived as their
// kind alone. The script asked for an instance variable grape-entity never
// sets and had no key for a symbol, and an unreadable condition was then
// dropped by the reader, so the 41 fields they gate, custom_attributes on
// seventeen entities among them, read downstream as sent on every response.
// The script now goes through each condition class's public reader, which
// raises rather than reads nil if grape-entity renames it, and this command
// refuses to write or to pass a record holding a condition that carries
// neither text, hash nor symbol.
//
// # Fine-grained authorization
//
// Since schema version 4 the same boot records what each route and each
// GraphQL element demands of a fine-grained personal access token, which is
// what issue 952 needs to say per action which permissions a token must be
// granted. GitLab's own permission tasks walk the same objects and are not
// loaded in a production image, so the script repeats their walk:
//
//   - every route's `route_setting :authorization`, key for key as
//     lib/api/helpers.rb reads it, a callable boundary located and quoted
//     like a block condition, and any key it does not know recorded by name;
//   - the permission vocabulary: every assignable permission, deprecated ones
//     kept, with the raw permissions it expands to and the words GitLab's
//     refusal prints, every raw permission, and for each raw one the first
//     assignable GitLab names and the first one a token can actually be
//     granted, which differ for seventeen at 19.4.1;
//   - the anonymous policy evaluated on an unsaved public project, with every
//     feature enabled and every licensed feature made available, and on an
//     unsaved public group with its namespace settings, which is what GitLab
//     serves a token beyond its grant; the role file is a lower bound of it,
//     and an evaluation that fails is refused with the error GitLab raised
//     rather than recorded as a set nobody could produce;
//   - every GraphQL object type with whether the granular check runs on it,
//     its abilities, its directives and the signature of every object-typed
//     field, every union and interface with its possible types, every
//     mutation with the directives GitLab's runtime check reads (its class's)
//     and, only where it differs, the reading GitLab's permission task makes
//     of its field, every field-level directive, and the undeclared set
//     computed with GitLab's own todo rule beside the authorization_todo.txt
//     the image ships, its parent_authorizes: half computed by the image's
//     own ParentAuthorizesCheck rather than by a reading of it made here.
//
// -check refuses a record that lacks either block, falls below the
// fine-grained floors, maps a raw permission to an assignable that is not its
// own or offers one no token can hold, declares a permission GitLab does not
// define or no assignable expands to, declares permissions with no boundary,
// names a boundary type GitLab does not resolve, carries a key or argument
// nothing reads, holds a directive with both a skip and permissions or
// neither, holds a mutation whose field and class GitLab's two readers would
// disagree about, computes an undeclared set that differs from GitLab's list,
// leaves an abstract type without members or a field leading nowhere, or
// holds a public set that does not say how it was produced. The generator
// refuses to write the same record. -check alone also refuses a source block
// whose figures, the four the provenance always carried, the fine-grained
// ones, keyset_routes and authenticating_routes, are not what the content
// gives, since a passing run prints them as the record's own.
//
// # Keyset pagination
//
// Since schema version 5 the boot also records which routes reach a keyset
// paginator and by which parameter their next page is asked, which is what
// issue 1165 needs to hold a list action's page_token to its route. GitLab
// reads pagination=keyset without declaring it: at 19.5.0 four of the 53
// routes whose code reaches a keyset paginator declare `pagination`, and 22
// declare no cursor either, because the helper or the pager serving the page
// reads both from params on its own. So the script walks the instruction
// sequence of each route's block, and of every helper of GitLab's own it
// calls on the endpoint, and records each place that calls one:
//
//   - paginate_with_strategies, asked by `cursor` or, where the call passes
//     `use_cursor: false`, by `id_after` and `id_before`. Which of its two
//     paginators GitLab takes, and whether it serves a keyset page at all,
//     depends on the model of the relation it is handed, which the walk
//     cannot see: `cursor` is what a model declaring keyset orderings is
//     asked by, and on one declaring none GitLab answers every keyset
//     request with 405 (the service account token lists at 19.5.0), so the
//     record says where a keyset page can be served rather than that it is;
//   - GitalyKeysetPager, and a finder executed with `gitaly_pagination: true`,
//     both asked by `page_token`;
//   - a route writing its own next link or cursor headers through
//     Gitlab::Pagination::Keyset::HeaderBuilder, asked by what the hash it
//     hands the builder names (`last` on the registry tags);
//   - keyset_paginate, asked by the param it is handed as its cursor;
//   - a route writing the cursor headers of a page it built itself through
//     Gitlab::Pagination::Keyset::CursorBasedRequestContext, asked by
//     `cursor`: the work item routes of 19.6, offset behind an opaque cursor.
//     The context paginate_with_strategies builds for its own keyset page,
//     in lib/api/helpers/pagination_strategies.rb, is not one: the helper's
//     call is the site, and the gate refuses a record that says otherwise;
//   - a route handing the token of its next page back in a header it writes
//     itself, X-Next-Page-Token, with no Link beside it: the policy store
//     listings of 19.7, which refuse a page number with 400. The parameter is
//     what the header's name says after X-Next-. Recorded since schema
//     version 9.
//
// Each site is located, quoted, and named with the helpers the walk went
// through to reach it and the feature flags it is behind, with their defaults:
// the commit list pages by keyset only behind commits_keyset_pagination, which
// GitLab ships off. The parameter each library paginator names is not copied
// into the script: it has each one write a next link and reads the parameter
// back, so a release that renames one changes the record rather than leaving
// it wrong.
//
// -check refuses a version 5 record without the probe of the paginators, which
// is what a version 4 script labeled 5 produces, one below the keyset floor,
// a site naming a paginator nothing reads, no location or no cursor, and,
// since the walk never follows a call on another object, a route that
// declares a cursor parameter and records no site asked by it. The generator
// refuses to write the same record, and the source block carries the count.
//
// # Authentication
//
// Since schema version 7 the boot also records where each route's code
// refuses an anonymous request, which is what issue 1891 needs to keep a read
// off the public question. From 19.6 GitLab serves a request its public access
// rule alone admits, a fine-grained token's on a public project or group whose
// grant lacks the permission, as an anonymous one, so a route that asks for a
// signed-in user refuses it with the permission the grant lacks, and the
// public anonymous set cannot say which routes ask before any policy is
// consulted. The script walks the instruction sequences Grape runs before a
// route serves, the before, before_validation and after_validation filters in
// that order and then the route's block, and records the first call that
// reaches authenticate! on every request, directly or through helpers of the
// endpoint (authenticated_as_admin! among them), with its place, its line and
// the chain of calls. It errs toward recording nothing, which leaves a read to
// GitLab as before:
//
//   - a call is recorded only where no branch or jump ahead of it can skip it,
//     no return precedes it and no rescue clause covers it or anything ahead
//     of it, so the issue list's `authenticate! unless params[:scope] ==
//     'all'` is not recorded;
//   - a call inside a block handed to another call is not recorded, since the
//     block may never run;
//   - authenticate_non_get!, which lets GET and HEAD through, is read as an
//     authentication of every route mounted for another method and of no GET
//     or HEAD.
//
// -check refuses a version 7 record with fewer authenticating routes than the
// floor, which is what a walk that half ran or a version 6 script labeled 7
// produces; one leaving fewer GET routes anonymous than the floor on the other
// side, which is a walk that read a helper many classes share as one that
// refuses, a record in which every route authenticates included; and a site
// that names a place the reader does not know, ends at no helper that refuses,
// carries no file and line, or is authenticate_non_get! on a GET or HEAD
// route. The generator refuses to write the same record, and the source block
// carries the count as authenticating_routes, which -check holds to the
// content with the other figures.
//
// Since schema version 8 each param also carries what its Grape `values:`
// admits (issue 1882): values, the finite set as strings, or values_rule, a
// range as Grape prints it or a lambda named by its file and line, which reads
// the instance per request and is not evaluated. The route half of R-ENUM
// holds every published string enum to the set. -check and the generator
// refuse a record with fewer valued params than the floor in values.go, which
// is an introspection that does not read them, and a param carrying both a set
// and a rule; the source block carries the count as valued_params.
//
// Since schema version 9 a directive also carries per_target, the argument
// GitLab 19.7 added to GranularScope: a mutation declaring it checks its
// permissions on the project or the group of every target it resolves, where
// any other checks them on the one boundary its arguments name. A version 8
// script refuses to write a record from 19.7, since it reads every argument of
// a directive or none. -check refuses a per_target directive that names no
// boundary type, or names a boundary or a boundary argument beside it, as
// GitLab's own validator does.
//
// # What it cannot give
//
// One released version and one edition. The static record is pinned to master,
// so a field merged after the latest release is in that record and not in this
// one. For a 1:1 surface that is the right direction, since an endpoint nobody
// can call yet is not a gap, but it is a difference and the record says which
// version it is.
//
// Nor where a hash or a symbol condition was written. grape-entity keeps a
// block condition's Proc, which knows its file, and for the other two kinds
// only the options they test, while an exposure records no location of its
// own. The record therefore quotes all three kinds and locates only blocks, so
// an edition read from a condition's file never answers ee for the other two:
// an epic's reference is gated by `if: { with_reference: true }` in
// ee/lib/api/entities/epic.rb and reads with no edition.
//
// And it cannot correct a wrong annotation. GET /api/v4/keys is annotated
// APIEntitiesUserWithAdmin and the endpoint presents an SSH key with a user
// under it; reading the annotation from the running router gives the same
// wrong answer as reading it from the document, because it is the same
// annotation. Only calling the endpoint settles that.
//
// # Usage
//
//	go run ./cmd/gen_api_live/                       # boot, introspect, write
//	go run ./cmd/gen_api_live/ -check                # gate the committed record, no Docker
//	go run ./cmd/gen_api_live/ -dump introspect.json # write from an existing dump
//	go run ./cmd/gen_api_live/ -keep                 # leave the container running
//
// The boot takes a few minutes the first time, while the image is pulled, and
// about forty seconds afterwards. It needs no license and no fixtures: the
// Enterprise classes are loaded whatever the license says, because a license
// gates feature_available? when a request is served and not when a class is
// defined.
package main
