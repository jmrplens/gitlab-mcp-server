# Orbit live test fixtures

> **Diátaxis type**: How-to · **Audience**: 🛠️ Contributors & maintainers

The Orbit handler live tests in `test/e2e/orbit/live_test.go`
exercise the real `https://gitlab.com/api/v4/orbit/*` endpoints against
the `jmrp-oss/orbit-fixtures` group on gitlab.com, a subgroup of the
top-level group that was named `plens1` and then
`gitlab-mcp-server-orbit-fixtures` before it became `jmrp-oss` (see
[The fixture namespace](#the-fixture-namespace)). Those tests are gated
behind the `orbitlive` build tag and require `GITLAB_COM_TOKEN` in the
environment. This document explains the data they expect and how to
re-provision it.

The file holds 20 tests and 144 subtests, and every query they send but one is written in GQL, the only query language GitLab.com has accepted since 2026-10-15 (issue 1414). One subtest checks that the query language GitLab.com describes is the GQL `orbit.query` teaches, and another sends the one exception, a query written in the JSON DSL GitLab.com removed on 2026-10-27, as text, and checks what the caller is told when GitLab.com refuses it. One test holds the licensing tier the server detects to at least the tier of the plan GitLab.com reports for the fixture namespace's top-level group (issue 1224), which Orbit access has no part in since GitLab.com grants it by add-on or trial whatever the plan; the member who does not administer a paid group, the case issue 1224 was found in, is held by `TestDetectTier_GitLabDotComMember_ResolvesTheTopLevelGroupsPlan` in `internal/gitlab`. One holds the release GitLab.com reports to the fine-grained action table's own release or the prerelease right after it (issue 1023), so GitLab.com moving past the table fails a run, and another holds that rule against a stand-in table with no network. One measures the query route against a token carrying `read_api` alone and runs only with `GITLAB_COM_READ_API_TOKEN`, and another holds that measurement's reading of GitLab's refusal against a stand-in, with no network. One runs the nine reads issues 1209, 1586 and 1587 added, and two hold against a stand-in, with no network, that its response format and command list subtests fail on an answer with no version, schema or command they read. Two hold against a stand-in, with no network, that a subtest reading what the fixture setup provisions fails on an answer with no row, and that the `SKIP` and `LIMIT` subtest passes only on the second project of the namespace by id (issue 1588). The last four hold against a stand-in, with no network, which answers make a subtest skip because GitLab.com does not serve Orbit to the token, that a null a handler reports makes it skip only when GitLab, asked again, answers null too, that an index the graph status handler does not report skips a test that needs the fixture namespace only when GitLab, asked again, answers that index null too, and that a top-level group's Orbit access the handler does not report skips its subtest only when the token is below the Owner role there and GitLab answers Orbit turned on (see [Access since Orbit's general availability](#access-since-orbits-general-availability)).

## The fixture namespace

The fixtures are the two projects of `jmrp-oss/orbit-fixtures`, a public
subgroup of the top-level group `jmrp-oss` ("jmrp open source", id
134059988). That group has been in the GitLab for Open Source program
since 2026-10-26 (`GET /namespaces/134059988` reads `plan: opensource`),
which gives the whole top-level namespace Ultimate, and it is meant for
any of the maintainer's open
source work on gitlab.com, not for the fixtures alone. Orbit keys its
enrollment and its index by the group's id, so both survived each
rename. The program's Ultimate does not by itself entitle the group to
Orbit after Orbit's general availability, which grants Orbit only to a
group holding Orbit's own add-on or running an Orbit trial, whatever its
plan. The suite and the recorder need one of the two: [Access since
Orbit's general availability](#access-since-orbits-general-availability)
says what the group read on 2026-10-29, and issue 1589 tracks running the
suite and recording again once it holds one.

The default namespace is the subgroup rather than `jmrp-oss` because of
what the suite and the recorder count: they bound their projects with
`STARTS WITH '<namespace>/'`, read the ids of the projects that match,
and ask `graph_status` how many projects of the namespace are indexed.
Under `jmrp-oss` itself each of those would also take in every other
project the group comes to hold.

The program's terms bind everything in the top-level namespace,
subgroups included, so every project added to `jmrp-oss` follows them:

- **Every project carries an OSI-approved license.** Both fixture
  projects carry this repository's MIT `LICENSE`, and
  `test/fixtures/orbit/{kg,security}-fixtures/LICENSE` is the same file,
  so a project the setup provisions again carries it too, and a
  rerun adds it to a project that already exists without it. Both
  fixtures took theirs on 2026-10-26 by a push of their own, before the
  setup did that. GitLab
  reports the license it detects as `license.key` of
  `GET /projects/:id?license=true`; check it before moving a project in,
  a fork above all, since a repository that mixes licenses may not be
  detected as one.
- **Every project and every group is public.** The setup creates
  its projects public unless `ORBIT_FIXTURES_VISIBILITY` says otherwise,
  and every subgroup has to be created with `visibility: public`, which
  is not necessarily the create call's default.
- **The namespace may hold one private project**, which the program
  allows for a project that holds sensitive data. Neither fixture is that
  project: `security-fixtures` holds only fake secrets, every file in it
  is already public in this repository, and its vulnerability report
  stays visible to members alone, so the allowance stays free for a real
  need. Other private work stays in the maintainer's personal namespace.

The subscription is not renewed on its own: the program asks for its
form to be submitted again every year. The project that sat in the group
scheduled for deletion since 2026-10-19
(`orbit-review-2026-10-deletion_scheduled-87502032`) was removed for good
on 2026-10-26, before anything else in the group changed, because the
program counts every project in the namespace and that one was private
and carried no license.

## What the tests need

Every query the tests send but one is written in GQL, the read-only
language based on openCypher 9 that GitLab.com compiles every query in
since 2026-10-15, and each of those was answered `200` against the
fixture namespace, then `plens1`, on 2026-10-17. On 2026-10-26, against
`jmrp-oss/orbit-fixtures`, every one of them was answered `200` again
but two, which GitLab.com has refused since: `PAGE` (issue 1527) and a
shortest path that names no relationship type (issue 1528); both are
written the way GitLab.com takes them now, `SKIP` and `LIMIT`, and a
shortest path over a named relationship type. The one query not written
in GQL is the JSON query DSL the suite used before, sent as text, which
GitLab.com refuses now, and the subtest that sends it holds what a caller
is told about it.

`TestOrbitLiveGitLabCom` and `TestOrbitLiveGitLabCom_ShapeDiscovery`
are self-contained: they bound their projects by path
(`WHERE p.full_path STARTS WITH 'jmrp-oss/orbit-fixtures/'`) and
use no hardcoded project ids; the ids a statement carries are read from
the graph first. They will return rows against any namespace that has at
least:

- a `Project` matching `{full_path: '<namespace>/kg-fixtures'}`
- a `Project` matching `{full_path: '<namespace>/security-fixtures'}`
- at least one `Milestone` with `{state: 'active'}`
- at least one `MergeRequest` with `{source_branch: 'feature/restock-helper'}`
- at least one detected `Vulnerability`

`TestOrbitLiveGitLabCom_Fixtures` matches by content
(`f.path ENDS WITH '.py'`, `{state: 'detected'}`, etc.) so it works
against any namespace once the indexer has had time to scan the fixture
content. The subtests that read what the setup provisions, the two
projects, the merge request, the issues of `kg-fixtures` as `WorkItem`
nodes in the project and the project's neighbors, fail on an answer with
no row. Such an answer means the index has not caught up with what the
setup made or the graph lost it, as it lost the merge request and the
issues after the move of 2026-10-26 (issue 1588): `make orbit-wait-indexer`
waits for `READY` with both projects indexed, but goes on with a warning
once its timeout passes, and the suite can be run without it, so the
indexing state is what tells the two apart.

`TestOrbitLiveGitLabCom_FeatureCoverage` exercises every documented
GQL pattern at least once against the namespace: comparison, list and
string predicates joined by `AND`, multi-node patterns with a
relationship type, aggregations grouped by a property and by a node
with `count`, `sum`, `max` and `avg`, `ORDER BY`, the virtual `diff` and
`content` properties, `SKIP` and `LIMIT`, an id range, incoming neighbors of one
relationship type, `properties(n)` and the procedure GQL calls for the
ontology of one entity. A subtest that reads what a namespace may or may
not hold is informational: it passes as long as the API accepts the
statement and returns a valid envelope, even with `row_count=0`. The ones
that read the fixture merge request, what joins it to its project and the
project's incoming neighbors fail on an answer with no row, and the
`SKIP` and `LIMIT` page is held to the second fixture project by id and to
its `has_more`.

The four subtests that read the fixture merge request
(`MergeRequest_in_kg_fixtures`, `Traversal_project_to_merge_requests`,
`Aggregation_grouped_by_node_with_relationship` and
`Traversal_merge_request_with_diff_property`) skip instead of failing on an
answer with no row in one case alone: the setup could not make the merge
request as the token's role (see [As a Developer](#as-a-developer)). Before
it skips, the suite asks GitLab, outside the Orbit handlers, for the merge
requests from `feature/restock-helper` of `kg-fixtures` itself into `main`,
for the token's role there (`Project.maxAccessLevel`) and for `main`'s
`developers_can_push` and `developers_can_merge`. It skips only when GitLab
holds no such merge request, the role is Developer, and `main` does not let
Developers push or does not let them merge. The skip names the role and what
`main` withholds. Every other empty answer still fails, each with GitLab's
answer beside it:

- a merge request GitLab holds, in any state, whose absence from the graph
  is then the index's;
- a Maintainer, or a Developer whom `main` lets push and merge, either of
  whom the setup could have made it as;
- a role below Developer;
- no `main`, no role, or a failure to ask.

`TestMergedFixtureRun_AnAnswerWithNoRow_SkipsOnlyWhenGitLabWithheldTheMergeRequest`
holds that decision against a stand-in, without a token. Nothing else in
the suite needs more than the Developer role, so nothing else skips for
it. A fixture project that is missing still fails, because a Maintainer
creates the projects.

## Reproducing the fixtures

```bash
# 1. Create a personal access token with api + write_repository scopes
# 2. Run the setup with the namespace and token (or set both in .env and
#    run make orbit-setup-fixtures)

GITLAB_COM_TOKEN=glpat-... \
ORBIT_FIXTURES_NAMESPACE=mynamespace \
go run ./cmd/orbit_fixtures/ setup
```

The setup is `cmd/orbit_fixtures`, which replaced
`scripts/setup-orbit-fixtures.sh` (issue 1114, item 7); see
[cmd utilities](cmd-utilities.md#orbit_fixtures) for how it is held to
what the script did. It is **idempotent**: it checks for existing resources through
the API and leaves those in place. A project that already exists is
reconciled rather than skipped: every fixture file git tracks that it
lacks is added in one commit, with the bytes committed at `HEAD` rather
than the working tree's, and then its visibility is set. A project
holding GitLab's README alone, which is what a first push that failed
leaves, takes the fixture's README in that commit too, and one
provisioned before the `LICENSE` existed takes the `LICENSE`. A rerun
that finds everything in line changes nothing.
The squash-merged merge request of `kg-fixtures` is checked the same way
(issue 1428): one from `feature/restock-helper` already merged is left
alone, an open one is merged, a closed one is reopened and merged while its
branch is there and replaced by a new one when the branch is gone. With no
merge request at all, a branch left by a run that pushed it and then failed
to open the merge request is opened as it is, since a new commit pushed over
it is not a fast-forward and GitLab refuses it. Only a merge request from
`kg-fixtures` itself into `main` counts: the project is public, so a fork
can open one from a branch of the same name, and the setup merges what it
picks with the operator's token. Every page of the list is read before it
chooses, since merge requests from forks can push the fixture's own off
the first page. The merge
is asked for once GitLab has finished checking the merge request
(`detailed_merge_status`), read every two seconds for at most 60 reads
(`ORBIT_FIXTURES_MERGE_POLL_SECONDS` sets the seconds between two), and
a run whose merge GitLab fails or answers with the merge request still
unmerged stops with GitLab's answer, while a merge GitLab refuses the token
for lack of permission is left undone and listed (see
[As a Developer](#as-a-developer)). Before that fix the setup script treated a
merge request in any state as provisioned and asked for the merge with a
`POST`, a route GitLab does not have (the merge is a `PUT`), without
reading the answer, which is how the first fixture merge request on
GitLab.com, opened in June 2026, came to be closed unmerged in September
while the script said it had merged it.
The namespace may be a subgroup, as the default
`jmrp-oss/orbit-fixtures` is: the setup looks each project up by its
full path with every slash encoded. It creates the projects public, as
`jmrp-oss` requires and as they are to live under `gitlab-community`;
set `ORBIT_FIXTURES_VISIBILITY=private` for a private group of your own,
since GitLab refuses a public project in a private group: a non-public
visibility is refused outright under `jmrp-oss`, which allows one
private project, and under `gitlab-community`, the community's shared
group, whether the namespace names the group by its path, in any case,
or by a numeric group id, since the group GitLab resolves is checked
again before anything is written.
`make orbit-setup-fixtures`
and `make test-e2e-gitlab-com` hand this setting and the others on from
their command line, else the environment, else `.env` (see the
orchestrator below).

### As a Developer

Under `gitlab-community` the fixture projects are created by a Maintainer
of the subgroup, and the fixture account holds the Developer role in them
(issue 2019). The setup works on projects somebody else created:

- A project holding GitLab's README alone has that README replaced by the
  fixture's in the commit that adds the fixture tree.
- An empty repository (`empty_repo`) is not read. The setup gives it the
  whole fixture tree as the first commit of `main`, through the commits API.
- A visibility the project already holds is not set again.

A step GitLab refuses the token for lack of permission does not stop the
run. The refusal is a `401` or `403`, or, for a project creation, the `400`
GitLab answers in a namespace the account may not create projects in. The
setup names the step, the project and the role or setting it takes, and
skips the steps that depend on it:

- A project it could not create gets none of its labels, milestone, issues
  or environments.
- A project whose commit of the fixture files was refused keeps its
  visibility, since files come before visibility: a project is not made
  public without its `LICENSE`.
- No fixture merge request is opened when `main` lacks
  `src/acme/orders/fulfillment.py`, the file it changes, because its commit
  was refused. A refused commit of other files, a `LICENSE` alone, does not
  stop it.

The rest goes on: `security-fixtures` is still reconciled after a
refusal in `kg-fixtures`. The run ends with a `Not done` list of every step
left undone and why, and exits `3`, or `0` with `-allow-refused`. Any other
failure stops the run with exit code `1`, as before.

The refusals a Developer meets, and what each needs:

| Step                                             | What GitLab asks for                                                                                              |
| ------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------- |
| Create the project                               | The role the group's *Roles allowed to create projects* setting names: an Owner creates it, with a README         |
| Set the visibility                               | Maintainer or above in the project                                                                                |
| Commit the fixture files to `main`               | A role `main`'s protection lists under *Allowed to push and merge*                                                |
| First commit of an empty repository              | A role the group's default branch protection lets push the first commit; or a Maintainer creates it with a README |
| Merge the fixture merge request into `main`      | A role `main`'s protection lists under *Allowed to merge*                                                         |
| Labels and the milestone                         | Reporter or above                                                                                                 |
| Environments, the branch push, the merge request | Developer or above                                                                                                |

So a Developer provisions everything once a Maintainer has created the two
projects, made them public, and let Developers push to and merge into
`main`; the default protection of `main` lets only Maintainers do either.
While GitLab holds no fixture merge request and the token is a Developer
whom `main` does not let push or merge, the four live subtests that read the
merge request skip with that reason. Once a merge request exists, in any
state, they no longer skip: an answer with a row passes, and an empty answer
fails (see [What the tests need](#what-the-tests-need)).
`make test-e2e-gitlab-com` runs the setup with `-allow-refused`
(`ORBIT_SETUP_FLAGS`) so that the chain goes on to the indexer wait, the
live tests and the record. `make orbit-setup-fixtures` alone fails on a
step left undone. Pass `ORBIT_SETUP_FLAGS=-allow-refused` to it to have it
succeed all the same.

`make gen-orbit-record` needs nothing a Developer lacks. It reads the six
Orbit routes and queries `kg-fixtures` by path. It reads neither the merge
request nor anything the merge adds, and a Developer of `community-members`
read the `READY` index and queried it on 2026-12-07.

Reading the fixtures through Orbit takes a role in their **group**, not in
the projects. GitLab builds the namespaces a token reaches in the graph from
its group memberships at Reporter or above, direct or through a group share
(`Analytics::Orbit::MemberGroups` reads `Search::GroupsFinder` with
`min_access_level: REPORTER`), so a membership of a project does not count.
Reporter reaches the index and the nodes `kg-fixtures` populates, but not
those of `security-fixtures`: every node under `config/ontology/nodes/security/`
in `gitlab-org/orbit/knowledge-graph` (`Vulnerability`, `Finding`,
`SecurityScan` and the identifier, occurrence and scanner nodes) declares
`required_role: security_manager`, the Security Manager role (25), which sits
between Reporter (20) and Developer (30). The fixture group therefore needs
Security Manager or above, which is Developer in practice.
On 2026-12-09 the fixture account was a Developer of both projects of
`gitlab-community/community-projects/jmrp` and a Guest of that group,
inherited from the root: the group's index read `null`, a query bounded to its
path or naming a project's id returned no row, and the live suite skipped
every test that needs the fixture namespace, while `community-members`, where
the account is a Developer of the group, still read `READY` and answered. The
setup is unaffected, since every step it takes is a REST or git call the
project role allows. The indexer wait and the recorder need Reporter or
above in the fixture group or one of its ancestors, and the live suite, whose
vulnerability queries read the security nodes, needs Developer there.

### What the setup creates

| Project                  | Content                                                                                                                                                                                                             | Why                                                                                                                                                                                      |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<ns>/kg-fixtures`       | MIT `LICENSE` + Python package `acme.orders` (7 source files, 2 test files) + `.gitlab-ci.yml` (4 stages, 5 jobs, SAST, Secret-Detection) + 7 labels + 1 milestone + 5 issues + 2 environments + 1 squash-merged MR | Populates File, Definition, Directory, ImportedSymbol, Branch, MergeRequest, MergeRequestDiff, MergeRequestDiffFile, Note, Label, Milestone, WorkItem, Pipeline, Job, Stage, Environment |
| `<ns>/security-fixtures` | MIT `LICENSE` + intentionally vulnerable code (hard-coded AWS keys, SQL injection, weak MD5 hashing, `eval()`) + 4 GitLab-managed security scanning templates                                                       | Populates Vulnerability, Finding, SecurityScan, VulnerabilityIdentifier, VulnerabilityOccurrence, VulnerabilityScanner                                                                   |

The setup provisions everything from `test/fixtures/orbit/{kg,security}-fixtures/`
in this repo. The fixture content is committed and reproducible, so
no external state is needed.

### Fixture reproduction flow

The end-to-end fixture lifecycle has four phases: validate the environment, provision the namespace, push the projects, then let the indexer catch up. A `flowchart LR` is the right tool here because the phases are sequential and side-effecting (each one mutates state in the next), and readers need to see at a glance that nothing happens between setup and the live tests until the indexer has indexed the rows.

```mermaid
flowchart LR
    A[orbit_fixtures setup] -->|idempotent requests| B[GitLab.com API]
    B -->|creates| C[kg-fixtures project]
    B -->|creates| D[security-fixtures project]
    C -->|push events| E[Orbit indexer]
    D -->|push events| E
    E -->|scans & links| F[indexed rows]
    F -->|query returns row_count > 0| G[live tests pass]
```

## Optional: mirror a public GitLab repo

The setup accepts `-mirror-cli` (`ORBIT_FIXTURES_MIRROR=true` through
make) to additionally push
`gitlab-org/cli` (the glab CLI, ~10k files, 1k stars, 1000+ branches)
into `<ns>/glab-mirror`. The mirror takes several minutes and adds
real-world data: hundreds of MergeRequests, real CI runs on main,
real cross-file `ImportedSymbol` references.

```bash
GITLAB_COM_TOKEN=glpat-... \
ORBIT_FIXTURES_NAMESPACE=mynamespace \
go run ./cmd/orbit_fixtures/ setup -mirror-cli
```

Re-runs are safe: the mirror step checks for project existence and
pushes nothing to one already present, whose visibility alone it sets.

## Indexer behavior

The Orbit indexer is eventually consistent. After a fresh push:

1. The indexer picks up the new content within 1 to 5 minutes.
2. `indexing.state` may transiently report `"error"` even while
   `last_completed_at` advances and row counts keep growing. This is
   a GitLab-side artifact, not a fixture issue.
3. `make orbit-wait-indexer` waits for `READY` with both projects
   indexed, or for its timeout, before the suite runs. The subtests
   that read what the setup provisions fail on an empty answer; the
   rest are informational and pass with any `row_count`.

If a provisioned read fails with no row, the graph does not hold the
resource yet or no longer holds it: the wait goes on with a warning when
its timeout passes, so read whether it printed one. Ask GraphQL what the
indexer knows,
`group(fullPath: "<ns>") { orbit { indexing { state projects { indexed notIndexed } } } }`
(`GET /api/v4/orbit/graph_status`, which answered this until 2026-10-28,
was removed by gitlab-org/gitlab!264745).

### Access since Orbit's general availability

Since 29 October 2026 GitLab.com serves a namespace's index and queries
only for a top-level group with the `orbit_promo` add-on or a running
Orbit trial; the plan no longer counts. `jmrp-oss` lost access between
09:21:35 and 09:22:17 UTC that day (the `state` of its Orbit `access` turned from
`LICENSED`/`BETA` to `TRIAL_NOT_ELIGIBLE`), after which the index of
`jmrp-oss/orbit-fixtures` answers `indexing: null` and every query
`403 No Orbit enabled namespaces available`. The service status, the
schema, and the MCP tool list and command catalog still answered the
token until about 09:32 UTC, and by 09:51 UTC `serviceStatus` answered
`null` and the MCP endpoint `403` too. Starting a trial is the
maintainer's decision and has not been taken; the Orbit team was asked in
gitlab-org/orbit/knowledge-graph#1425.

#### Access through gitlab-community since 2026-12-07

The Orbit team answered there on 2026-12-07: Orbit has been turned on
for the `gitlab-community` group since 2026-11-25, and will not be for
`jmrp-oss`. The fixture account is served Orbit through it, as a
Developer of `gitlab-community/community-members` and, through that
group's shares, of `community-projects` and `gitlab-org` below the same
root. Read with `GITLAB_COM_TOKEN` that day:

- the service status answered `HEALTHY` at Orbit 1.11.0, the schema
  loaded, and the tools of the Orbit MCP endpoint answered;
- Orbit's `enabled` is `true` on every `gitlab-community` group, and
  the index is `READY` in `community-members` (6 projects indexed),
  `community-projects` (1808) and `gitlab-org` (94);
- a query bounded to `gitlab-community/` returns rows;
- at the root, `graph_status` answers the access, the trial and the index
  `null`, since GitLab answers the access and the trial to the group's
  Owner alone and reports the account's role there as `NO_ACCESS` (the
  role it reports, `maxAccessLevel`, counts only a membership of the
  group itself, and the account holds none at the root).

By 2026-12-09 the share of `community-projects` no longer held: the account
read Guest there, inherited from the root, and that group's index answered
`null`, while `community-members` and `gitlab-org` still read Developer and
`READY`.

With `ORBIT_FIXTURES_NAMESPACE=gitlab-community/community-members` the
`FixtureNamespace` group of `TestOrbitLiveGitLabCom` passes 10 of 10, and
the subtests that read what the setup provisions fail, since no fixture
project exists under `gitlab-community` yet. The fixtures move there
once a `gitlab-community` Owner grants the account a subgroup it can
create projects in: the account cannot create a project anywhere under
`gitlab-community` today, since in every group its role is below the one
the group's project creation level requires. GitLab counts a share for
that, and the account is a Guest at the root through the share of
`community-members` at Guest, where the level is `maintainer`; a direct
Developer of `community-members`, where it is `owner`; and a Developer
of `community-projects` and `gitlab-org` through the share of
`community-members` at Developer, where it is `maintainer`. The one
subgroup whose level is `developer`,
`community-projects/2026-02-ai-hackathon`, is archived. The two
projects of `jmrp-oss/orbit-fixtures` are then transferred into that
subgroup, which keeps their merge request, issues, pipelines and
detected vulnerabilities and runs no new pipeline, and a transfer moved the
projects' nodes within about three minutes on 2026-10-26 (below). Until
then the default namespace stays `jmrp-oss/orbit-fixtures`, the
committed record keeps its recording of 2026-10-29, and a run against
`gitlab-community` is made by hand with an `ORBIT_FIXTURES_NAMESPACE`
override.

The live suite skips a subtest when GitLab.com does not serve it Orbit,
naming GitLab's answer, and fails it on any other error, since that says
something about the handler. A subtest that needs the fixture namespace
runs under `requireOrbitServed` in `test/e2e/orbit/live_test.go`, which
asks the namespace's index first and skips only when the handler reports
no index and GitLab, asked for that index again with a document of the
test's own, answers it `null` too. GitLab's GraphQL API answers a
namespace Orbit is not served for with `null` rather than a refusal, so a
`403` or any other refusal of that request fails the test, and
`TestFixtureNamespaceServed_AnIndexTheHandlerDoesNotReport_IsAskedOfGitLabAgain`
holds that against a stand-in. One that needs only the account (the
service status, the schema in every format, the tool list and the query
language, in `TestOrbitLiveGitLabCom`, `TestOrbitLiveGitLabCom_DSL` and
`TestOrbitLiveGitLabCom_SchemaFormats`) runs under `skipUnlessServed`,
which skips on the two answers GitLab.com gave the account that morning:
`null` where the handler reads (`orbit.ErrOrbitUnavailable`) and the
Orbit MCP endpoint's permission refusal, a `403` that carries no RFC 6750
code and does not refuse the account itself. A `null` is skipped on only
when GitLab, asked for the same field again with a document of the
test's own, answers it `null` too, so a handler that reads `null` where
GitLab sent a value fails its subtest. A `401`, a scope refusal, a
blocked account or a `404` still fails, and
`TestNotServed_ThroughTheAccountLevelHandlers_ReadsGitLabsAnswer` and
`TestSkipUnlessServed_ANullTheHandlerReports_IsAskedOfGitLabAgain` hold
that reading against a stand-in. A recording made while GitLab.com does
not serve Orbit needs `ORBIT_RECORD_FLAGS=-allow-unanswered` (below).

What says which is the top-level group's own Orbit `access` and `trial`,
which `graph_status` publishes. GitLab answers them for a top-level group
alone, to a token with the Owner role there (`read_orbit_setting` and
`read_orbit_trial`), and `null` for a subgroup or a project, the fixture
namespace among them, so `graph_status` of `jmrp-oss` reports them and that
of `jmrp-oss/orbit-fixtures` does not. GitLab.com serves the index under
`LICENSED` or `TRIAL_ACTIVE` access; at 16:58 UTC on 2026-10-29 `jmrp-oss`
read `TRIAL_NOT_ELIGIBLE` with the `turn_on_denial_reason`
`PURCHASE_REQUIRED`, a trial `NOT_ELIGIBLE` with no credit left, and Orbit
turned off (`enabled: false`). The state does not decide the index on its
own: GitLab reads the state from the `orbit_promo` add-on and from
CustomersDot, and serves the index from the add-on and the trial it
recorded, which an hourly job ends after CustomersDot does, so an index can
still come under `TRIAL_STATUS_UNAVAILABLE` or a trial that has just ended.
The live suite asks it in `GraphStatus_top_level_access`, which runs with
or without access and reports the state, the trial and whether an index
came. When the handler reports no access there, the subtest asks GitLab
again, with a document of its own, for the token's role in the group and
for the group's Orbit `enabled` and `access`: it skips, naming the role,
only when the role is below Owner, the access is `null` again and Orbit
is turned on, which is what `gitlab-community` answers the fixture
account. An Owner answered no access, an access GitLab answers where the
handler reported none, no `enabled`, Orbit turned off, no group and a
failure to ask still fail it, and
`TestTopLevelAccess_AnAccessTheHandlerDoesNotReport_SkipsOnlyBelowTheOwnerRole`
holds that reading against a stand-in.

Renaming or moving the group does not reach the projects' nodes. When
`plens1` became `gitlab-mcp-server-orbit-fixtures` on 2026-10-26, the
`Group` node carried the new path and `graph_status` answered for the
new path when they were first checked, but every `Project` node kept
`plens1/...` as its `full_path` four hours later, so each query that
bounds a project by path found nothing under the new name. A rename
changes the group's row and the routes, not the projects' rows, and a
node moved only once its project's own row changed: editing each fixture
project's description, and then restoring it, moved both nodes to the
new path within two minutes, while the project scheduled for deletion,
whose row nobody changed, was still the node
`plens1/orbit-review-2026-10-deletion_scheduled-87502032` that
afternoon.

The move into `jmrp-oss/orbit-fixtures` on 2026-10-26 was ordered
around that: the top-level group was renamed before both projects were
transferred into the new subgroup, because a transfer changes each
project's own row and its traversal path, which a rename of the group
above them does not. Transferring first would have left the nodes on the
old prefix again. No description edit was needed this time. A minute or
so after the transfers, `graph_status` of the subgroup still counted 0
of its 2 projects indexed; within three minutes of them it counted 2,
and the query below listed both. By then each project had also taken its
`LICENSE` push and been made public. More than an hour after the change
to public both nodes still read `visibility_level: private`, so that
change had not reached them and did not move them; the transfer or the
`LICENSE` push did, and which of the two is not known.

After a rename or a transfer, check two things before running the suite
or recording, since they follow different columns and did not move
together after the first rename:

- GraphQL `group(fullPath: "<ns>") { orbit { indexing { projects { indexed } } } }`
  reports `indexed` equal to the number of fixture projects. It counts
  by traversal path, and a recording refuses a namespace it counts no
  indexed project in.
- `MATCH (p:Project) WHERE p.full_path STARTS WITH '<ns>/' RETURN p.full_path`
  lists both fixture projects, which is what every subtest that bounds a
  project by path relies on.

## Project layout

```text
test/fixtures/orbit/
├── kg-fixtures/
│   ├── LICENSE
│   ├── README.md
│   ├── pyproject.toml
│   ├── .gitlab-ci.yml
│   ├── src/acme/__init__.py
│   ├── src/acme/orders/__init__.py
│   ├── src/acme/orders/__main__.py
│   ├── src/acme/orders/cli.py
│   ├── src/acme/orders/fulfillment.py
│   ├── src/acme/orders/models.py
│   ├── src/acme/orders/pricing.py
│   └── tests/
│       ├── test_fulfillment.py
│       └── test_pricing.py
└── security-fixtures/
    ├── LICENSE
    ├── README.md
    ├── pyproject.toml
    ├── .gitlab-ci.yml
    ├── src/acme/__init__.py
    ├── src/acme/orders/__init__.py
    ├── src/acme/orders/auth.py
    ├── src/acme/orders/legacy_db.py
    └── tests/
        └── test_smoke.py
```

Both fixture sets are intentionally small (a few hundred lines each)
so the Orbit indexer can process them within a couple of minutes.

## Running the live tests

```bash
# Unit + integration tests (does not run the live tests, which need the orbitlive tag)
go test ./internal/tools/orbit/

# Live integration test (gated by build tag and token)
GITLAB_COM_TOKEN=glpat-... \
  go test -tags orbitlive -count=1 -v ./test/e2e/orbit/
```

Override the fixture namespace with `ORBIT_FIXTURES_NAMESPACE`:

```bash
GITLAB_COM_TOKEN=glpat-... \
ORBIT_FIXTURES_NAMESPACE=acme-research \
  go test -tags orbitlive -count=1 -v -run 'TestOrbitLiveGitLabCom_Fixtures' ./test/e2e/orbit/
```

## Orchestrator: `make test-e2e-gitlab-com`

The `make test-e2e-gitlab-com` target chains its sub-targets in order. The first three must succeed (in order) before the live tests run; `orbit-wait-indexer` proceeds with a warning if the indexer does not catch up in time, so the live tests are the source of truth for end-to-end readiness. The setup runs there with `-allow-refused`, so a step GitLab refuses the account for lack of permission, which it lists, does not stop the chain either ([As a Developer](#as-a-developer)). A `sequenceDiagram` is the right tool here because the five Orbit sub-targets share a single `.env`-driven state, the make process is the actor that runs them, and the diagram clarifies that `orbit-ensure-token` is a prerequisite of every other Orbit step (it is listed as a dependency of the four that follow it, even though it only appears once in the visible top-level chain).

The four sub-targets that read a fixture setting (`orbit-setup-fixtures`, `orbit-wait-indexer`, `orbit-run-live-tests` and `gen-orbit-record`) take each of `ORBIT_FIXTURES_NAMESPACE`, `ORBIT_FIXTURES_GITLAB_URL`, `ORBIT_FIXTURES_MIRROR`, `ORBIT_FIXTURES_INDEXER_TIMEOUT` and `ORBIT_FIXTURES_VISIBILITY` from the make command line, then the environment, then `.env`, and only then from the Makefile's default. Each recipe sources `.env` after make has written its text, so the `orbit_setting` function of the `Makefile` writes the shell expression that makes that choice; before issue 1535 a setting `.env` alone gave was replaced by the default, and the setup, the indexer wait, the live suite and the recording all went to `jmrp-oss/orbit-fixtures` without a word. `TestOrbitTargets_FixtureSettings_CommandLineThenEnvironmentThenDotEnv` in `cmd/gen_orbit_record` renders each recipe with `make -n` and runs it against stand-ins to hold that order.

```mermaid
sequenceDiagram
    participant Dev as Developer
    participant Make as make test-e2e-gitlab-com
    participant GL as GitLab.com API
    participant IDX as Orbit Indexer
    participant Go as go test

    Dev->>Make: make test-e2e-gitlab-com
    Make->>Make: orbit-ensure-token<br/>(validate .env, GITLAB_COM_TOKEN)
    Make->>GL: orbit-setup-fixtures<br/>POST kg-fixtures + security-fixtures
    GL-->>Make: 201 Created (or 200 if existing)
    Make->>IDX: orbit-wait-indexer<br/>poll the group's Orbit indexing (GraphQL) until READY
    IDX-->>Make: state, indexed, not indexed
    alt READY, nothing left out, both fixtures indexed
        Make->>Go: orbit-run-live-tests<br/>go test -tags orbitlive ./test/e2e/orbit/
    else timeout
        Make->>Go: proceed with warning<br/>(live tests are tolerant)
    end
    Go-->>Dev: PASS / FAIL with row_count assertions
    Make->>GL: gen-orbit-record<br/>the first six actions, through the handlers
    GL-->>Make: answers, reduced to their key trees
    Make-->>Dev: key tree unchanged, or every changed key and exit 1
```

After the live tests the target re-records the answers with `make gen-orbit-record`, described below, and ends with `orbit-graphql-documents-live`, which is not about Orbit: it is `check-graphql-documents-live` with `GITLAB_COM_TOKEN` handed on as `GITLAB_TOKEN` beside `GITLAB_URL=https://gitlab.com`, so the introspection of gitlab.com names the GitLab version it judged the documents against. The schema itself does not depend on the account: on 2026-12-07 an anonymous introspection and one made with the token, served Orbit through `gitlab-community`, listed the same 29,245 type, field, input field and enum value names, 236 of them Orbit's, so neither that check nor the pin of `make gen-graphql-schema` names a namespace or needed to move with the fixtures.

## Recording the answers: `make gen-orbit-record`

What GitLab.com answers the first six of the fifteen Orbit actions is recorded here, since no self-managed GitLab serves Orbit and the query route and the MCP endpoint have no response schema anywhere GitLab publishes one, and committed as `docs/development/orbit-responses.json`. The nine issues 1209, 1586 and 1587 added are not recorded until the recording made for them, which a GitLab.com namespace with Orbit access has to answer. Since GitLab.com removed five of the six REST routes on 2026-10-27 and -28, the six actions read three sources: GitLab's GraphQL API (`orbit.status`, the structured `orbit.schema`, `orbit.graph_status`), the Orbit MCP endpoint `POST /api/v4/orbit/mcp` (`orbit.tools`, `orbit.dsl`, the llm `orbit.schema`) and `POST /api/v4/orbit/query`. `cmd/gen_orbit_record` calls each Orbit handler through a proxy on the loopback interface that forwards to GitLab.com with `GITLAB_COM_TOKEN`, so the requests recorded are the ones the server builds. Every call is a read. It asks about the fixture namespace (`ORBIT_FIXTURES_NAMESPACE`, `jmrp-oss/orbit-fixtures` by default): the indexing status of the namespace and a traversal of `<namespace>/kg-fixtures`, which is why the fixtures above have to be indexed before a recording means anything.

The record holds, per call, the action and variant, the output type the handler returned, the parameter names the request carried, and the key tree of the answer with the JSON kinds seen at each path. Since schema version 4 a call to GraphQL or to the MCP endpoint also names its operation (`query OrbitServiceStatus`, `tools/call list_commands`) and the names of its variables or tool arguments, and its key tree is taken from the part the handler reads (`root`): the field below `data` for GraphQL, a connection recorded as the list it pages and its `pageInfo` left out, the JSON-RPC `result` of `tools/list`, and the text of a tool result, decoded when it is JSON. The status and the index are one call each (`default`, `full_path`), since GraphQL renders no llm text. Its source names the Orbit version and the query grammar GitLab.com published beside the answers, a SHA-256 of the description and input schema of the `query_graph` command `orbit.dsl` returns (schema version 3 of the record, since GitLab.com reads GQL; version 2 named the JSON query DSL by its `$id` and `version`, and the check refuses a version 2 record by its version and a version 3 record still naming it as one not in the form the generator writes), and a re-recording that finds a different grammar fails until the record is committed, which is the prompt to read `orbit.query`'s guidance against the new language. The query calls send a GQL statement, the fixture project by its path. It holds no value: a subtree whose keys are data (the query command's input schema, a tool's input schema, the rows a query returns) is kept as its root and marked verbatim, and a key outside one that is not an identifier fails the recording. That second rule stops data that cannot be a name, not data shaped like one: a map keyed by identifier-shaped data would be recorded as keys, which is why such a subtree has to be named verbatim in `cmd/gen_orbit_record/calls.go`. `make audit-1to1-paths` holds the Orbit output types to it (see the Orbit paragraph of the audit_1to1 section in [cmd utilities](cmd-utilities.md#audit_1to1)).

A recording refuses to write anything when the fixture namespace is not indexed: a traversal of the fixture project that finds no row, or an indexing status that counts no indexed project, would record a tree without the paths the rows and counts carry. `orbit-wait-indexer` proceeds with a warning when it times out, so on a slow indexer the chain fails here, and the fix is to wait and run `make gen-orbit-record` again.

A recording also stops on a call GitLab refuses the account (`401`, `403`, GraphQL `null` where the handler reads, or, for a fixture namespace that is itself a top-level group, its Orbit access with no index beside it), unless it is told GitLab may: `make gen-orbit-record ORBIT_RECORD_FLAGS=-allow-unanswered` then carries the call from the record at HEAD when that record sent the same request, dated with the day it was answered (`retrieved_at`, and that day is held to the same window), and otherwise lists it under `unrecorded` with GitLab's answer and the time. The record of 2026-10-29 was made that way at 09:28 UTC, after the fixture namespace lost access: the status, the schema in its three variants, the tool list and the query language were answered through their new sources, the three query calls were carried from the recording of 2026-10-26 (`POST /orbit/query`, the same request), and `orbit.graph_status (full_path)` is unrecorded, its GraphQL document having never been answered for this account. A call listed as unrecorded leaves its output type unjudged by R-PATH until a recording made with access answers it.

A re-recording prints every key GitLab.com added, dropped or changed against the record committed at HEAD, which it reads through git rather than from the file it has just rewritten. When the key tree differs it writes the new record and exits 1, and every later run does the same until the record is committed, so `make test-e2e-gitlab-com` stays red until somebody has read the change, run the audit and committed the record. `make check-orbit-record` is the offline gate CI runs on the committed file, and it fails every branch once the record is older than the shared staleness window in `cmd/internal/provenance`. Only somebody holding a GitLab.com token entitled to Orbit and this fixture namespace can refresh it, unlike the Docker-regenerated records, so plan the refresh before the window closes. The same gate is step 24 of `make analyze` and a step of CI's generated-artifacts job.

The recording is what found that `orbit.schema` sent its format as `format`, which Grape reserves and GitLab.com answers 406 to, that every Orbit route taking a response format refuses `json` (`/orbit/tools` takes none), and that the llm DSL grammar arrived as a JSON string, which `orbit.dsl` published as its text until GitLab.com moved to GQL. Since then (issue 1414) `orbit.query` sends GQL text as the body's query string, takes `gql` as a response format beside `raw` and `llm`, forwarded a JSON object as written until gitlab-org/gitlab!261947 removed the JSON DSL on 2026-10-27 (GitLab.com has refused an object since with `400 query is invalid`, and the `query` parameter is a string since), answers GitLab.com's refusal of a JSON query written as text with a hint that it reads GQL, and `orbit.dsl` read `GET /orbit/agent/commands?command_names=query_graph`, since `GET /orbit/schema/dsl` answers 404, until that route was removed too and `orbit.dsl` moved to `list_commands` of the MCP endpoint.

```bash
make gen-orbit-record                                   # record, GITLAB_COM_TOKEN from .env
make gen-orbit-record ORBIT_FIXTURES_NAMESPACE=acme     # against another fixture namespace
make gen-orbit-record ORBIT_RECORD_FLAGS=-allow-unanswered  # record past what GitLab refuses the account
make check-orbit-record                                 # the offline gate
```
