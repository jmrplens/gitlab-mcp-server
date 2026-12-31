---
title: "ADR-0028: The build of the instance is read from GitLab and kept apart from the licensing tier"
status: "Accepted"
date: "2026-12-28"
authors: "jmrplens"
tags: ["tier", "edition", "catalog", "configuration", "decision"]
supersedes: ""
superseded_by: ""
---

# ADR-0028: The build of the instance is read from GitLab and kept apart from the licensing tier

## Status

Accepted, 2026-12-28, by the maintainer in the final audit of release 3.11.0, on the rule that
the server never offers an instance what its GitLab edition does not have, even where GitLab
documents it as Free. The contributor reference is
[Tier Gating](../tier-gating.md#the-build-of-the-instance).

## Context

The catalog was filtered by one axis, the licensing tier, whose lowest value is Free. Two
different GitLab installations are Free: Community Edition, and Enterprise Edition without a
license. GitLab mounts the routes and declares the parameters of its `ee/` directory on the
second whatever the license says, and gates only some of them by a licensed feature. So "Free"
named two catalogs, and one of them had to be served wrong.

Measured on 2026-12-28 against GitLab 19.7.0, Community and unlicensed Enterprise Edition:

- **Eighteen actions exist on every Enterprise Edition build and on no Community Edition one**:
  the license administration, the billable and pending members of a group, release evidence, the
  CI/CD configuration merge request and the token exchange. Seven of them were served as Free, so
  a Community Edition instance was offered routes it answers with `404`. Eleven were filed as
  Premium, so an unlicensed Enterprise Edition was told it needs a license it does not need.
  Six more were found later in GitLab's source, without a trial on an instance: the storage moves
  of a group, which the code holds behind an administrator and no license. That makes twenty-four.
- **A parameter Community Edition does not declare is dropped without a word.**
  `approved_by_ids` in `merge_request.list` returned every merge request there, and the answer
  carried nothing that said the filter was ignored. A model that filters by approver and is
  handed the whole list reports it as filtered.
- **A GraphQL document is refused whole for one field the schema lacks**, so the work item reads
  and writes, which select Enterprise Edition widgets, failed on Community Edition altogether.

Neither the tier nor its pin says which build is installed. `ce` was accepted as a value of
`GITLAB_MCP_TIER` and always meant the Free tier, and an operator who pinned `ultimate` on a
Community Edition instance was served 530 actions that GitLab answers with `404`.

## Decision

**Which build of GitLab an instance runs is a second axis beside the tier. It is always read from
GitLab, no setting names it, and what only an Enterprise Edition build has is served where
GitLab says that build is running.**

- **What reads it**: the `enterprise` field and the `-ee` suffix of `GET /version`, and, when that
  leaves the question open, how `GET /license` is answered. Enterprise Edition mounts that route
  whatever the license. A `404` counts as Community Edition only with the body GitLab's own API
  gives an unmounted route, since a proxy answers `404` as well.
- **What declares it**: `ActionSpec.EnterpriseBuildOnly` on an action, the struct tag
  `build:"ee"` on an input, and `ActionRoute.MemberNeeds` on the members of an object the caller
  fills, which the instance settings are, and on a single value of an input. A paid tier implies the build, so nothing carries both.
- **A paid feature an administrator can open without a license is offered to Enterprise Edition**
  on Free, with the condition in its description (`ActionSpec.RegistrationFeatures` and the needs
  `registration` and `instance-registration`). GitLab's registration features open it, and nothing
  the server reads says whether they are on.
- **GitLab.com is a build of its own.** It runs the Enterprise Edition code and is given features
  no other instance has (`Gitlab::Saas`), so what needs GitLab.com is offered there alone and
  refused elsewhere with that reason. It is told by its host, as GitLab tells it.
- **Community Edition is Free.** A Premium or Ultimate pinned there is served as Free, with a WARN
  that names the pin. The pin says which license to assume, and that build takes none.
- **`ce` stays a spelling of `free`** and says nothing about the build. An instance named so that
  runs Enterprise Edition is served as Enterprise Edition, with one INFO line.
- **An instance that does not say is served by what the mistake would cost.** At Free the build
  is unknown and what only Enterprise Edition has is withheld and said to be, because the other
  mistake is silent. Under a pinned paid tier the pin is served as given until the first read,
  because the other mistake removes hundreds of actions and a wrong one is answered by GitLab.
- **An unread build is asked again** on the schedule of a provisional tier (`AUT-010`), whether or
  not the tier is provisional and under a pin too.
- **The published figures of the Free tier are Community Edition's**, and what an unlicensed
  Enterprise Edition adds is stated beside them.

## Alternatives considered

- **Let the operator name the build**, `ce` for Community Edition and a new value for the other.
  Rejected: GitLab answers the question to every token, so a setting could only agree with the
  answer or be wrong, and `ce` has meant the tier in every release.
- **A fourth tier between Free and Premium.** Rejected: the build is not a license. The tiers are
  ordered and detected from plans, and a "Free on Enterprise Edition" tier would have to be
  excluded from every comparison and message that speaks of what a license covers.
- **Serve the parameters everywhere and describe them as Enterprise Edition only.** Rejected: the
  model reads the description at best, GitLab says nothing when it is ignored, and the rule is
  that an instance is not offered what it does not have.
- **File everything in `ee/` as Premium.** That was the state of eleven actions. Rejected: it
  withholds from an unlicensed Enterprise Edition what GitLab gives it.
- **Honor a paid pin on Community Edition.** The pin was used as given before, to correct a
  detection that was wrong. Rejected: the detection can miss a license, and it cannot mistake the
  build, which the instance states.

## Consequences

### Positive

- POS-001: An action or a parameter declared as Enterprise Edition's is not offered on a
  Community Edition instance, and a call for one is answered with the build it needs instead of a
  `404` or an answer to a different question. This holds for what is declared, a value of a list
  included: a parameter or a value nobody marked is still offered
  ([Tier Gating](../tier-gating.md#the-build-of-the-instance)).
- POS-002: An Enterprise Edition instance without a license is served eleven actions it was
  refused, without any setting, and the twenty-eight an administrator can open there.
- POS-003: The work item actions run on Community Edition.
- POS-004: What the tool reference prints for the Free tier says which of the two instances it is
  about.

### Negative

- NEG-001: Community Edition loses seven actions that were listed and always failed, and the
  parameters it ignored are refused. A client that sent one now gets an error where it got an
  unfiltered answer.
- NEG-002: A pinned `premium` or `ultimate` no longer builds the paid catalog on a Community
  Edition instance. A deployment that relied on it to list the paid actions, such as a registry
  crawl against a stand-in, has to answer `GET /version` as an Enterprise Edition does.
- NEG-003: A start with a pinned tier reads the version, and the license route when that says
  nothing, where it asked nothing before. Neither read can fail the start.
- NEG-004: There are two Free catalogs in the configuration shapes, so a deployment that publishes
  a Community and an unlicensed Enterprise Edition instance builds one server more.
- NEG-005: A new action or input needs its build declared as well as its tier. The record of
  GitLab's routes does not say which of them live in `ee/`, so what the audits can hold is limited
  until it does ([Tier Gating](../tier-gating.md#the-build-of-the-instance)).
- NEG-006: An unlicensed Enterprise Edition whose registration features are off is offered what
  GitLab then refuses or ignores there. The description is what tells the model.

## Compliance

| Gate                                                                                                 | What it holds                                                                                                 |
| ---------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------- |
| `TestRegisterAll_CommunityEdition_LeavesOutTheEnterpriseBuildTools` (`internal/tools`)               | The twenty-four are absent on Community Edition and on an unread build, and present on Enterprise Edition     |
| `TestWorkItems_TierTags_CoverEveryEnterpriseWidget` and the build tests (`internal/tools/workitems`) | Every widget only Enterprise Edition defines is left out of the document Community Edition is sent            |
| `make audit-edition-tier` (`cmd/audit_edition_tier`)                                                 | The marks agree with the tiers, the instance class and the exceptions that cite Enterprise Edition code       |
| `test/e2e/stdio`                                                                                     | The real binary against a stand-in Community Edition, a stand-in Enterprise Edition and one that says neither |
| `make test-e2e-ce` and `make test-e2e-ee-free` (`test/e2e/gitlab/common`, `ce` and `eebuild`)        | The same scenarios on the two Free instances, and the twenty-four on the one that has them                    |

## References

- **REF-001**: [Tier Gating](../tier-gating.md), the contributor reference.
- **REF-002**: [ADR-0018](adr-0018-authorization-admits-per-action-gating.md), whose asymmetry
  decides what an unread tier is served as, and why an unread build at Free is the exception.
- **REF-003**: [ADR-0020](adr-0020-one-server-per-configuration-shape.md), whose shape key the
  build joins, and [ADR-0023](adr-0023-tenant-policy-is-declared-once.md), whose rows `AUT-003`
  and `AUT-010` record the policy.
- **REF-004**: The site:
  [GitLab edition compatibility](https://docs.jmrp.io/gitlab-mcp-server/compatibility/#gitlab-edition-compatibility).
