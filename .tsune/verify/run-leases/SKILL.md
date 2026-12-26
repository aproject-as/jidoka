---
name: run-leases
description: Use when changing how a runner takes a queued run, how a lease is renewed or swept, which runner messages the control plane accepts, or how a job retries after a lost runner.
tool: tlc
command: scripts/tlc.sh .tsune/verify/run-leases/RunLeases.tla
covers:
  - internal/engine/leases.go
  - internal/engine/advance.go#queueRun
  - internal/engine/engine.go#advance
  - internal/engine/engine.go#queueNextRun
  - internal/engine/durable.go#queueNextRun
  - internal/engine/assign.go#AssignMany
  - internal/engine/credentials.go#Heartbeat
  - internal/engine/engine.go#Complete
  - internal/engine/retry.go#defaultRetry
  - internal/controlplane/runner_protocol.go#ownedRun
  - internal/controlplane/runner_protocol.go#heartbeat
  - internal/controlplane/runner_protocol.go#complete
  - internal/jobs/store/run.go#AwaitsRun
  - internal/jobs/store/run.go#QueueRun
  - internal/jobs/store/run.go#ClaimRuns
  - internal/jobs/store/run.go#claimOne
  - internal/jobs/store/run.go#claim
  - internal/jobs/store/run.go#lockJobAndRun
  - internal/jobs/store/run.go#lockJobOf
  - internal/jobs/store/run.go#RenewLease
  - internal/jobs/store/run.go#CompleteRun
  - internal/jobs/store/run.go#ExpireLease
  - internal/jobs/store/intake.go#busy
  - internal/jobs/decide.go#transition
  - internal/jobs/decide.go#runEnded
  - internal/jobs/decide.go#failed
  - internal/jobs/decide.go#retryRun
  - internal/jobs/next_run.go#MayQueueRun
  - internal/jobs/retry.go#retry
  - internal/jobs/retry.go#newTurn
  - internal/runs/runs.go#Decide
  - internal/jobs/store/run_queue.go#claimQueuedRun
  - internal/jobs/store/run_queue.go#renewRun
  - internal/jobs/store/run_queue.go#ExpiredRuns
  - internal/jobs/store/run_queue.go#expireRun
  - internal/jobs/store/run_queue.go#stopRuns
  - internal/jobs/store/run_complete.go#lockRunning
  - internal/jobs/store/run_complete.go#finishRun
  - internal/jobs/store/run_jobs.go#countActiveRuns
  - internal/jobs/store/run_jobs.go#mayQueueRun
  - internal/jobs/store/queries/runs_shared.sql
sync_commit: 96fb263db3c1161446b3783f50479cc48be29425
---

# Run leases

`RunLeases.tla` models one job and its runs. It also models these actors:

- the requests and the job's workflow, which queue the runs
- the runners that take the runs and report on them
- the leader's sweep, which ends each run whose lease ran out as a lost run
- the person who cancels the job or gives it a new turn

`RunLeases.cfg` sets the constants. The command runs TLC on the model through `scripts/tlc.sh`.
The script fails when an invariant breaks, or when an action never runs. No property can then hold
only because nothing reaches the states that it constrains. TLC explores 140,702 distinct states
in about 7 seconds with two workers.

## Properties

Each property names the harm that a change does if it breaks the property.

### A lost run is retried at most twice

The default policy allows three runs of a turn when runners are lost. `retry.runner_lost` gives two
retries (`defaultRetry` in `internal/engine/retry.go`). A job whose runner is lost runs at most
three times in all, and then fails. The model takes the retries as the constant `Retries`, 2 in
`RunLeases.cfg`.

The model counts the runs of the job's current turn that a lost runner ended. These are the runs
that ended interrupted and that nobody cancelled. Either of two things ends such a run:

- The sweep ends it (`jobstore.ExpireLease`).
- Its runner stops it by itself. `runs.Decide` makes a run interrupted when its runner reports it
  cancelled.

Two invariants hold the bound:

- `LostRunsWithinRetries` says that a turn loses at most `Retries + 1` runs.
- `FailsWhenRetriesRunOut` says that the job is failed exactly when it lost `Retries + 1` runs. It
  fails at the last one, and never before.

`LostRunsWithinRetries` follows from `FailsWhenRetriesRunOut`, because a failed job queues no run.
TLC checks both. A change that breaks the bound breaks `FailsWhenRetriesRunOut` first, at the last
lost run.

A new turn counts from zero (`Job.newTurn`). A person starts one with a rerun, a reply or a comment
on the pull request. An answer that approves a gate or sends the job back starts one too. So does
a requeue by PR Steward or for a review bot. A run that settles does not start a new turn. The
merge gate run after it, a failed run's retry, or the run after a usage limit counts on from the
same number.

Harm if broken: a job whose runners keep dying runs without end and holds runner slots. Or the job
fails before it used its retries.

### Two runners never hold the same run

A runner holds a run while the run is `running` and the control plane handed the run to it
(`runs.runner`). Four invariants hold this property.

`OneRunnerPerRun` says that the control plane hands a run to one runner at most, ever. A claim
takes a run only while the run is queued (`claimQueuedRun`, which gives `ClaimRun`'s
`AND status = from_status` the state queued). No run is queued again.

`OnlyTheHolderIsHeard` says that the control plane renews a lease or records a completion only for
the runner that holds the run. `runnerProtocol.ownedRun` checks the runner, and `lockRunning`
checks that the run is `running`. A runner's run can end as lost because the runner crashed, or
because the network cut it off and it kept running. Either way, that runner gets cancel for its
heartbeats and an error for its completion.

`SweepEndsOnlyRunOutLeases` says that the sweep ends as lost only a run whose lease ran out. That
run stays interrupted with its lease run out. A heartbeat that renews the lease after the sweep
listed the run wins (`ExpireRun`'s `AND lease_expires_at <= now`).

`OneLiveRunPerJob` says that the retry is a new run, queued only once the lost run ended. At
most one queued or running run is its job's turn. `ExpireLease` ends the run in the transaction
that tells its job. `QueueRun` counts the queued and the running runs in its own transaction, and
`Job.MayQueueRun` refuses when there is one. A run that someone cancelled can still run beside a
later one, but its end never moves the job (`Run.CancelRequested`).

Harm if broken: two runners work on the job's branch at once. Or a lost runner's late result lands
on its retry's turn, or the control plane retries a live runner's run under it.

## Where the model departs from the code

### Scope

- **One job.** Jobs share no run and no lease. The claim, a heartbeat, a completion and the sweep
  each lock the row of the run's own job. A second job would only interleave steps that cannot
  affect the first.
- **Time is abstract.** A lease can run out at any step while its run runs (`LeaseRunsOut`),
  whatever the 30-second heartbeat and the 10-minute lease would allow. A retry's backoff and a
  run's wait for a runner are steps like any other. The model covers more orders than real timings
  allow, never fewer.
- **Small constants.** Two runners let two race for one run, and let one report on the other's
  run. `Retries = 2` is the default, so the model checks three runs as the code ships. The model
  has four runs: the three that a turn can lose, and one more. The extra run is for a run that
  settles first, a person's next turn, or a broken retry to lose. Runners are symmetric, which
  halves the states.

### Runners

Runners are untrusted and keep no state. Any runner can take a queued run at any step. Any runner
can also send a heartbeat or a completion about any run, at any step. A message that the control
plane refuses changes nothing. These cases follow:

- A crash is a runner that sends nothing more.
- A partition is a runner that sends nothing for a while.
- A late return is a message that arrives after the sweep.

The model also covers a restarted runner, and a runner that names another runner's run. It does
not model slots, the stream, `Exchange`, acks and resends. A resent completion is one more message
about a run that no longer runs.

### Reports and turns

- **A report carries only its outcome.** It says that the run settled, or that someone cancelled it.
  A run settles when it succeeds, fails, times out or waits at a gate. After a run settles, the job
  either works on or its turn settles, and the model tries both. The job works on to the merge gate
  run, a failed run's retry, or the run after a usage limit.
- **The model does not tell the ends of a turn apart.** Done, in review, waiting at a gate and
  failed at a step each end the turn and let a person start the next.
- **A person's turn comes only when no run is queued or running.** `NewTurn` stands for
  every event that calls `Job.newTurn` while the job has no such run. The model leaves out a reply
  to a working job. That reply restarts the count at the active run, as `NewTurn` restarts it at
  the next. If that run would end the turn, the job runs again and the count restarts once more
  (`replyRuns`).
- **A cancel comes only while the job works.** A cancel in review or at a gate ends a turn with no
  run, as a settled turn does.

### The store and the server

- **A claim takes one run.** `ClaimRuns` claims several runs in one transaction. Each run belongs
  to a different job, and each claim goes through `claimQueuedRun` under the lock of its own job. So
  for the one job of the model, a batch claim is a claim.
- **A project's cap never holds a claim back.** `ClaimRuns` passes over a run of a job that holds no
  place while its project's places are taken, and the run stays queued. The model lets every claim
  through, so it covers every order that the cap allows. Each property is an invariant, and an
  invariant holds on any subset of those orders.
- **`AwaitsRun` is not in the model.** A request on any server and the job's workflow both queue
  runs, and each asks `AwaitsRun` first, in a transaction of its own. The answer can be old when
  `QueueRun` runs. So `QueueRun` asks again under the lock of the job's row, and only that answer
  counts. A refusal changes nothing.
- **The sweep handles its whole listing before it lists again.** A leader that stops halfway leaves
  the rest of its listing for later. A second leader's pass meets the same checks in
  `ExpireLease`.
- **An ended run keeps no lease.** Every read of `runs.lease_expires_at` is of a running run, so
  the model forgets the lease of a run that its runner ended. It keeps the lease of a run that the
  sweep ended, which `SweepEndsOnlyRunOutLeases` reads.
- **The ownership check reads `runs.runner` inside the transaction.** `runnerProtocol.ownedRun`
  reads it before. The claim writes it once, so both read the same value.
- **One retry policy for every run.** A reload can change `retry.runner_lost` between runs, and the
  end of each run reads the factory that the run was queued with. The property then holds
  for the policy that each end reads.

### What the model leaves out

These never renew a lease or count a lost runner:

- a refused run (`Engine.refuse` fails the job)
- a job that fails before it queues a run (`jobstore.CannotRun`), as when its pipeline is gone
- a queued run's queue timeout (`jobstore.TimeOutQueue`)
- step output (`IngestEvents`, which `lockRunning` guards as it guards a completion)
- `RefreshToken`
- a database error that makes a runner resend

The model also leaves out the job's branch. A runner whose run ended as lost still holds the forge
token that the control plane gave it. It can push with that token until the token expires. The
control plane refuses its reports but cannot stop its pushes.
