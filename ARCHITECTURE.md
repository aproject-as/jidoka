# Architecture

Tsune has one Go control plane and any number of runners. The control plane holds every job and
embeds a React web app written in TypeScript. The web app talks to the control plane through a
TypeScript client generated from the public API contract in `api/tsune/v1`
([ADR 0003](docs/adr/0003-api-contract.md)). Runners dial out with the runner protocol in
`api/runner/v1`.

[GLOSSARY.md](GLOSSARY.md) defines every term on this page, such as job, run, step and runner.

## The principles

Domain-driven design and hexagonal architecture are the core principles
([ADR 0035](docs/adr/0035-domain-driven-and-hexagonal.md)). Each module owns its words, its rules and
its data. The core says what it needs in ports, and HTTP, databases, forges and runners are adapters
around it. The code moves to this design in steps, and the record says what does not follow it yet.

## The parts

```mermaid
flowchart LR
    Assign[Web app, Run API] --> Intake
    Schedule[Automations & issue trackers] --> Intake
    Intake --> Store[(SQLite or PostgreSQL)]
    Store --> Engine[Job engine & PR Steward]
    Engine --> Queue[Run queue]
    Local[Local runner] -->|runner protocol stream| Queue
    Docker[Docker / gVisor runner] -->|runner protocol stream| Queue
    Kube[Kubernetes runner] -->|runner protocol stream| Queue
    Local --> Steps[Pipeline steps in an empty workspace]
    Docker --> Container[Hardened container / runsc per run]
    Kube --> Job[gVisor Job per run]
    Steps --> Forge[Forge: branch, PR, comments]
    Container --> Forge
    Job --> Forge
```

- **Control plane.** It stores jobs, runs, automations, users, tokens and pipelines in SQLite or
  PostgreSQL (`DATABASE_URL`). It never runs a step. Both database engines take their schema from
  one migration history in `internal/database/migrations/`
  ([ADR 0004](docs/adr/0004-schema-migrations.md)).
- **Runners.** Runners dial out to the control plane, so a runner behind a firewall needs no
  inbound route.
- **Web app.** Its pages are **Home**, **Jobs**, **Pipelines**, **Agents**, **Automations**,
  **Evals**, **Runners**, **Insights** and **Settings**.
- **Terminal interface.** `tsune` with no command starts it. [`internal/tui`](internal/tui) has the screens
  and a port for the server. `internal/cli` fills that port through the public API.
- **Public site.** `site/` holds a static page, apart from the binary and the web app
  ([ADR 0030](docs/adr/0030-the-public-site-is-static-files.md)). GitHub Pages serves it at
  <https://tsune.dev/>.
- **Live changes.** Edits to `config.yaml` or `factory/` apply live with `tsune reload`.

## A job's life

A job passes through six stages. Each stage has one owner.

| Stage | Owner | What happens |
| --- | --- | --- |
| Intake | [`internal/sources`](internal/sources) | A request becomes a job |
| Decide | [`internal/jobs`](internal/jobs) | An event changes the job's state |
| Orchestrate | [`internal/engine`](internal/engine) | The job's workflow does what the job waits for |
| Run | A runner | The runner executes the steps |
| Ship | The merge gate run and the job's workflow | The merge gate run judges the pull request, and the workflow merges it |
| Tell | The engine | Tsune tells the world outside about the job |

### Intake

Every job starts through `sources.Intake`. A request comes from the web app, the
[run API](docs/run-api.md), an automation, a linked trigger, an
[issue tracker](docs/trackers.md) or an eval. Each request has a source key, so a request that
comes twice starts one job.

### Decide

`jobs.Decide` is the only place where a job's state changes. It takes a job and an event, and
returns the next job and its effects, with no I/O. The jobs store appends the event to the job's
event log, and writes the effects in the same transaction
([ADR 0007](docs/adr/0007-job-event-log.md)).

[`internal/jobs/testdata/decide.golden`](internal/jobs/testdata/decide.golden) lists every state
against every event, including the moves that a job cannot make.

### Orchestrate

Each job is a DBOS workflow behind the `Orchestrator` port
([ADR 0013](docs/adr/0013-durable-execution-with-dbos.md)). The workflow's one step is
`Engine.Advance`. It does what the job waits for: it queues a run, times out a queued run or a
gate, or looks at the pull request. A request that starts a job, or that has a person's decision,
queues the next run itself. The workflow queues that run only if the request did not.

### Run

A runner holds one Connect stream to the control plane, the
[runner protocol](docs/runner-protocol.md). It gets a run only when it has the labels, the
harnesses and the isolation that the pipeline needs. It runs the steps in order, in one
workspace. A 10-minute lease, which heartbeats renew, lets a lost runner's run move to another
runner ([Runners](docs/runners.md)).

### Ship

Some pipelines have a merge gate run, as the default pipeline does. In such a pipeline, the merge
gate run follows a run that ends with an open pull request. The merge gate run starts at the pull
request's head, in a fresh workspace
([ADR 0019](docs/adr/0019-the-merge-gate-runs-as-a-run-of-its-own.md)).

The job's workflow then watches the pull request. It merges only when the project's `auto_merge`
is on, the merge gate approved the change as `low` risk, and every check passes. PR Steward queues
a fix run when a check fails, the branch conflicts, or a reviewer asks for changes on the pull
request ([PR Steward](docs/pr-steward.md)).

### Tell

Tsune sends some things outside itself: a tracker update, an issue comment, the `notify.webhook`
post, trace spans and child jobs. Each is an `outbox` row. The jobs store writes the row with the
event that causes it, and the engine delivers it
([ADR 0010](docs/adr/0010-transactional-outbox.md)).

## Job states

| State | Meaning |
| --- | --- |
| `working` | A run is queued or running |
| `waiting` | Paused at a human approval gate, with a saved checkpoint. The runner slot is free until someone approves, denies or cancels the job, or the gate times out |
| `pr_ready` | A pull request is open, and no run is active |
| `done` | Finished, with no open pull request |
| `failed` | One of these: a step failed after its retries, Tsune could not save a gate checkpoint, an automation hit a gate without a timeout, or the pipeline is gone. Also when no runner took its run within the queue timeout, or the runner was lost more often than its retries allow |
| `cancelled` | Someone cancelled or denied the job, or a gate timed out. Its pull request stays open |

## Forges

A forge is a code host, such as GitHub. The control plane reaches every forge object through the
`forge.Forge` interface in `internal/forge`. These objects are pull requests, checks, merges,
reviews, comments, labels, issues, step tokens and web links.

- **Repository names.** A `RepoRef` names a repository by host, owner and name. Tsune stores it
  as `owner/name` on github.com, and as `host/owner/name` elsewhere. `forge.Forges` finds the
  forge for its host.
- **Steps.** Inside a run, steps reach the job's forge through `tsune` commands: `checkout`,
  `push`, `pr open` and `merge`. These commands use `forge.Step`, the part of a forge for one pull
  request, with the step's own token.
- **Adapters.** GitHub's adapter is `internal/forge/github`, through `gh`. Forgejo's adapter is
  `internal/forge/forgejo`, through its REST API.
- **Forgejo servers.** `forges:` in `config.yaml` names each Forgejo. A run tells its runner the
  forge's kind and its API root.

## The leader and the roles

Several control-plane processes can share one database. Then a `leader_leases` table makes sure
that only one of them runs the job workflows and the background loops, during rolling deploys
too.

The process that holds the `control-plane` lease in `leader_leases` runs these:

- the job workflows
- the outbox worker
- the automation schedules
- the tracker pollers
- the pruning

Every other process serves the API, and wakes workflows through a DBOS client.
`tsune start --role` runs one part of the control plane in a process
([ADR 0016](docs/adr/0016-control-plane-roles.md)).

## Where the code is

`cmd/tsune` is the one binary. `internal/` has one folder for each module. `api/` has the
contracts that others can import: the public API, the runner protocol with its SDK, and the job events.

`internal/jobclient` follows the changes of jobs through the public API, for the commands and the terminal interface.
`internal/jobwords` says in words how a job stands, for the commands and the terminal interface.
`internal/platform/termtext` has the filters for the text of others, and fits filtered text to the width of a terminal.

[ADR 0032](docs/adr/0032-modules-around-one-job-core.md) gives the layout and its reasons. The
dependency rule is data in [`internal/archtest`](internal/archtest/imports_test.go), which fails on an
import that breaks it.

## More to read

- [Factory](docs/factory.md) and [Pipelines](docs/pipelines.md): pipelines, agents, inputs and
  retries.
- [Gates](docs/gates.md), [Linked jobs](docs/linked-jobs.md) and [Merging](docs/merging.md):
  approvals, triggers and the merge gate.
- [Runners](docs/runners.md) and [Credentials](docs/credentials.md): where steps run, and what
  they can reach.
- [Configuration](docs/configuration.md): every setting in `config.yaml` and `runner.yaml`.
- [SECURITY.md](SECURITY.md): what a step can do.
- [Jobs and runs](docs/dev/jobs-and-runs.md), [Security in the code](docs/dev/security.md) and
  [Change paths](docs/dev/change-paths.md): the rules for a change of the code.
