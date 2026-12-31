# Enterprise Schema Checks

**How the Premium and Ultimate surface is verified** — what runs on a schedule with
no license, and what the maintainer runs by hand before a release.

> **Diátaxis type**: How-to & Explanation · **Audience**: 🛠️ Maintainers

The Enterprise-only tools were the least-checked part of this server for a long time,
and the reason was structural rather than accidental. `.github/workflows/e2e.yml` ran
the old suite against a GitLab CE image, and its Premium and Ultimate half sat behind
a second build tag that appeared in no workflow, so 41 files and 74 test functions
covering that surface were never compiled. Every package that turned out to hold a
broken GraphQL document was a package only that half covered. The rebuilt suite under
`test/e2e/gitlab` has no such half: every test file carries `e2e` alone, so the licensed
package `ee` is compiled and linted by the same run as everything else, and what still
needs a license is running it.

There are two checks, and they answer different questions.

## The scheduled re-probe: no license, weekly

`.github/workflows/ee-schema.yml` boots an **unlicensed** `gitlab/gitlab-ee:latest`,
introspects it, and validates every GraphQL document this repository sends against the
schema that instance serves. It needs no secret, no activation code, and nothing that
expires.

It works because of one fact worth stating plainly: **an unlicensed GitLab EE serves
the whole Enterprise schema.** GitLab builds its GraphQL schema when the process boots,
and a license is applied afterwards against an already-healthy instance, so the schema
exists before any license does. Introspecting a booting `gitlab/gitlab-ee:latest`
returned 4233 types, including `Vulnerability`, `VulnerabilitySeverity`,
`PipelineSecurityReportFinding`, `Epic`, `Iteration`, `MergeTrain`,
`ComplianceFramework` and `RelativePositionType`. Licensing is enforced in resolvers
and in authorization, not by removing types, and a malformed document is refused at
validation, before either of those runs.

The same run reports where the pinned schema and the live one disagree **about a type
or field one of our documents touches**, an enum's values and a union's or interface's
members included, and asks the same of the documents client-go builds in a section of
its own. Whole-schema drift between two GitLab releases is thousands of lines and tells
nobody anything; the drift under the selection sets this server sends is a handful of
coordinates, and it is what turns the pin's age from an assumption into a number
somebody sees.

Run the same check locally against any instance:

```bash
# gitlab.com, which answers introspection to anyone
make check-graphql-documents-live

# any other instance, including a local unlicensed EE
make check-graphql-documents-live GRAPHQL_LIVE_URL=http://localhost:8929/api/graphql
```

**A Community Edition instance cannot be judged this way.** GitLab answers an
introspection from `public/-/graphql/introspection_result.json`, a file built once and
shipped in both images, so a `gitlab-ce` 19.7.0 image answers the Enterprise schema's
4932 types and refuses a query for most of them. Its own schema has 1821, and only the
application says so. Hand it to the same command as a file:

```bash
docker exec <container> gitlab-rails runner 'File.write("/tmp/ce.graphql", GitlabSchema.to_definition)'
docker cp <container>:/tmp/ce.graphql /tmp/ce.graphql
go run ./cmd/audit_graphql_documents/ -schema /tmp/ce.graphql
```

It refuses the documents of every paid action as well, which no Community Edition
session is served, so what to read is the rest. The documents assembled at run time are
not in it: `go test -overlay` with that file in place of
`internal/graphqlschema/gitlab-schema.graphql` has the unit suite judge those too.

Two failure modes are kept apart on purpose, because a job that goes red for a boring
reason is a job nobody reads, and that is how this whole class of defect survived:

- **The instance never became something to ask.** The image did not pull, or GitLab was
  not ready inside the window. The job summary says so in those words, and nothing was
  validated. It is a job-infrastructure failure with a different owner.
- **An instance that answered with less than a whole schema.** The re-probe refuses an
  introspection carrying fewer types than a GitLab schema has, the same floor
  `make check-graphql-schema` refuses a truncated pin with. Without it, every document
  would validate against the fragment that arrived and the run would report success for
  a question nobody asked, which is worse than not running at all.

**What this job is not:** it does not run the Enterprise test suite, because that needs
a license and there is not a durable one. See below.

## The licensed run: manual, before a release

This is the only layer that verifies what a licensed feature **does**, rather than
whether it can be asked for. It stays a manual pre-release step for a reason that is a
constraint and not a preference: the Enterprise licenses available here are 30-day
trials obtained one at a time, so a CI secret holding one is a job that goes red every
month for a reason unrelated to the code.

Running it once against a licensed Ultimate also settled what it is and is not good
for. The run passed with 398 tests, one skipped and two failures, and neither failure
was a security tool while three security tools could not work at all: every document
gitlab.com refuses was executed against a real Ultimate instance and reported success.
So a scheduled licensed run would not have caught the defect class the re-probe above
exists for. It catches the other one, which is a handler that returns an empty list on
purpose and a test that only asserts there was no error.

### What it needs

- A GitLab Enterprise trial activation code, obtained from
  <https://about.gitlab.com/free-trial/>. It is a 24-character activation code, not a
  license file. The e2e orchestrator (`test/e2e/internal/dockerrun/license.go`) finds
  it in `GITLAB_ACTIVATION_CODE`, in `ENTERPRISE_LICENSE`, or in the repository `.env`,
  and reuses a cached license at `test/e2e/.enterprise-license` when one is already
  there.
- Docker, and the memory for the container stack: GitLab alone peaks at about 10 GiB in
  a complete EE run and is capped at 12 GiB, and the runner and the fixture services
  need memory beside it. The Go process that drives the run, with the servers it
  starts, needs 14 GiB of its own.
- A host with room to spare. The container stack belongs on a bigger idle machine with
  the Go process local and pointed at it, rather than on a laptop that is also being
  used.

### How long it takes

About ten minutes of GitLab booting, setup and activation, then about seventy minutes
of tests, measured on 2026-10-04 against GitLab 19.4.1 EE. Budget an hour and a half end
to end.

### How to run it

```bash
export GITLAB_ACTIVATION_CODE=...   # the trial activation code
make test-e2e-ee
```

That target builds the server binary once, starts GitLab EE from
`test/e2e/docker-compose.yml` through the e2e orchestrator, `test/e2e/internal/dockerrun`,
waits for it, applies the license, registers the runner, runs the `common`, `eebuild` and
`ee` packages of `test/e2e/gitlab` against that binary over stdio and tears the stack down, leaving its
reports under `dist/e2e-reports/` and the calls it recorded under `dist/e2e-calls/ee`.
`make test-e2e-docker-enterprise` is the same target under its older name.

The package is the load-bearing part, not a tag. `ee` declares in its `TestMain` that
it needs a Premium or Ultimate license and refuses before it writes anything when the
instance it is pointed at has none, naming what it found; and the Free actions in
`common` run here too, on the licensed catalog, where schema pruning differs from the
CE one.

### Where its result belongs

The release rehearsal (`gh workflow run release.yml --ref <branch>`, described in
[Release Process](release-process.md)) is the moment to run it, so a
tag cannot be cut without somebody having looked at the result.

## What every push checks without a license

Two things about the licensed package need no GitLab at all. It is compiled in
the CI compile job, by the same `go test -tags e2e -c` that compiles the rest
of the rebuilt suite, and it is linted by the one `golangci-lint run` that
`make golangci-lint` performs with every e2e tag. Neither needs a step of its
own, because `test/e2e/gitlab/ee` is an ordinary package behind the ordinary
tag. The old suite's Enterprise half needed both, in passes of their own,
because it sat behind a second tag that excluded the CE half, so one run could
only ever see one of them; and until issue 570 neither pass existed, so nothing
had compiled those 41 files except a person running the licensed target by
hand, which is how nineteen helpers and four constants used only by CE tests
came to sit unused in files both halves shared without anyone knowing. The
static gate, `go run ./cmd/audit_e2e_coverage/ -static`, holds the rebuilt
layout to the shape that closed this: every file under `test/e2e/gitlab`
carries exactly `e2e`, and a test that needs Ultimate declares the tier.

The licensed run is still where the behavior is checked, and that is
unchanged. What changed is that the code it compiles is known to compile, and
to pass every linter, before anyone boots a GitLab for it.

## Why not just run the suite on a schedule

Because the license does not exist. Everything above follows from that one fact:
the schema question is answerable without a license and is therefore automated, and the
behavior question is not and is therefore a ritual with a person in it.
