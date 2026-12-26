---
name: merge-rule
description: Use when changing what lets Tsune merge a pull request or offer PR Steward a fix run, in Blocker, NewWatch and LookOnce, the hand-off Complete takes from a merge gate run, or the looks lookAt takes.
tool: go
command: just verify-merge-rule
covers:
  - api/runner/v1/merge.go#MergeGateAllows
  - internal/ship/watch.go
  - internal/ship/merge.go#Blocker
  - internal/step/contract/gate.go#Gate.Allows
  - internal/step/contract/merge_step.go#ParseMergeStep
  - internal/ship/gate.go#gateBlocker
  - internal/ship/review.go#mergeBlocker
  - internal/ship/tripwire.go#TripwireFindings
  - internal/step/contract/diff.go#DiffLines
  - internal/ship/push.go#Push
  - internal/ship/rebase.go#rebaseOntoMoved
  - internal/ship/starter.go#creditStarter
  - internal/ship/rerun.go
  - internal/engine/merge_gate.go
  - internal/engine/engine.go#Engine.Complete
  - internal/engine/engine.go#Engine.autoMerges
  - internal/engine/pulls.go
  - internal/engine/merge_order.go#Engine.mergeOrder
  - internal/engine/diagnosis.go#diagnose
  - internal/factory/merge.go
  - internal/jobs/decide.go#outcome
sync_commit: 026807e84a47fc15043f8452f5779bf625234c5b
---

# Merge rule

The `TestMergeRule` tests check when Tsune merges a pull request and when it offers PR Steward a
fix run. They are six tests in three files:

- The two tests in `internal/ship/merge_rule_test.go` search every hand-off, and every history of
  its pull request, that they can reach. They call the real `NewWatch` and `LookOnce` at each look.
- The three tests in `internal/engine/merge_rule_test.go` run short job histories through the real
  `Complete` and `lookAt`. They use the job store, the factory and the live settings.
- The test in `internal/engine/merge_order_test.go` runs a linked job that another job started
  `on_pr` through `lookAt`, before and after that job merges.

The check is in Go, not TLA+. The rule is a decision over the states that Tsune sees of one pull
request, with no concurrent actors to model. A search that calls the real functions cannot drift
from them.

## Properties

Each property names the harm that a change does if it breaks the property.

### A merge needs auto-merge, a low-risk gate and passing checks at the head

`LookOnce` calls `Merge` only for a hand-off that meets all of these conditions:

- The project's auto-merge is on.
- The job is not a forked job. Its pull request does the same work as another one, so only a person
  merges it.
- The job is not an eval job. Tsune closes its pull request.
- There is no hold.
- The engine has a `Writer`. Without one it reads no comments, so it would merge past one that says
  stop.
- A merge gate approved the change at low risk, in the exact words of `MergeGateAllows`. A hand-off
  with no merge gate verdict merges only when its merge step has no `--require-gate`.
- A review accepted the change, or the pipeline merges without a review.
- Every check on the head passed, and every check seen before a branch update came back on it.
- The tripwire found nothing in the forge's diff.
- A linked job that another job started `on_pr` waits until that job merged. `lookAt` reads the
  order from the job's request key and its parent, never from a run.

The merge names one of two heads: the head that the review saw, or the head that Tsune's own
branch update made. That head is the pull request's head.

A new head after a branch update counts as the update's head only when two things are true. First,
its parents are the old head and a commit on the base branch, as the forge reports them. Second,
the pull request's diff makes the edits that it made at the old head.

The control plane reads the merge step's flags from the factory, never from the run. It applies
the project's own auto-merge at the hand-off and at every look.

Harm if broken: a change lands on the base branch that no review or merge gate approved, or whose
checks failed or never ran.

### Only a merge gate run hands a pull request over

`Complete` starts a wait to merge (`Job.Shipping`) only for the hand-off of the merge gate run. It
ignores a hand-off from PR Steward's fix run. It also ignores a hand-off from the run that opened
the pull request. That holds in every pipeline, even one whose merge step has no merge gate run.
Only the merge gate run carries the merge step (`runPart`).

Tsune holds a hand-off that names a head other than the one that Tsune gave the run. It also holds
a hand-off that names no head.

PR Steward can send a fix run for a failed check, and the run's agent can say that the check is
flaky. That run pushed nothing. Its job goes back to the watch that the earlier hand-off started,
at the same head, with the check to run again. The fix run hands nothing over itself.

Tsune keeps the reviews that a run reports (`Completion.Reviews`) for later runs to read. The
reviews play no part in a hand-off.

Harm if broken: a run decides what merges, and that run's agents could change the files that the
merge step reads.

### PR Steward never overwrites a commit a person pushed

A look offers PR Steward a fix run (`Look.Steward`) only while the pull request's head is one that
Tsune can merge. That head is the head that the merge gate run judged, or one that Tsune's branch
update made from it.

A person can push a commit during the merge gate run or after it. Then the pull request stays with
that person, with no fix run, whether its checks failed or it conflicts. The watch that a hand-off
starts names the merge gate run's head, whatever head the run reported.

The fix run pushes with `tsune push`, which never forces. To name who started the job, it rewrites
only commits that are on no branch of `origin`.

The property holds at the look. The fix run checks out the tip of the job's branch, not the head
that the look saw. So a commit that a person pushed between the two is under the fix run's work from
the start. That is safe, because the next merge gate run judges the new head.

A person can also push a commit after the fix run's checkout. Then the forge refuses the push of the
fix run, and the person's commit stays as it is. What `tsune push` does next depends on the job's
new commits (`rebaseOntoMoved`):

- They can be plain commits of the job's own, on top of the branch that the run fetched last. Then
  `tsune push` rebases them onto the person's commit and pushes once more. The next merge gate run
  judges that head too.
- Otherwise, or on a conflict, the push fails and the run with it. A fix run that made a merge
  commit of the base branch is such a case.

`rebase_test.go` checks the rebase. The search does not. It checks only that the push never forces.

Harm if broken: an agent rewrites a person's work. Or a look sends an agent to a commit that a
person pushed and may still work on.

## Bounds

### The ship search

The ship search tries 576 hand-offs. They vary these inputs:

- auto-merge on and off
- a hold or none
- no merge gate verdict, or each decision at each risk
- an approval at low risk in other letter case, or with spaces, which holds the pull request
- each review verdict or none, with and without `--without-review`
- a head or none

The hand-offs start 22 distinct watches, and the search runs each watch to a fixed point.

Between two looks, the search tries each change that a forge can show:

- one or three minutes that pass
- twelve hours that pass while a check is pending
- a check that registers, passes or fails
- each merge state
- a person's push with or without its checks, or with a conflict, at any time, and so also while
  a branch update lands
- a branch update's head that shows as a merge of the old head and the base, with the same edits at
  other lines
- while an update lands, a person's merge of the old head and the base, with edits of their own

Within a look, the search tries every answer to each call that the look makes:

- the head's diff, a tripwire hit, or a diff that it cannot read
- a merge, or a refusal followed by each merge state or a person's push
- a branch update, a conflict, a conflict after a person's push, or another refusal

The search compares states with each wait reduced to the time since it started. It caps that time at
`StartGrace`, the longest that such a wait lasts. For a pending check it compares only whether the
check has a clock, because one event passes all of `PendingLimit`. Branch updates stop at three, as `LookOnce` stops
them. A person pushes twice at most, because a watch that names a head leaves the pull request
open after one push. The search takes about 37,200 looks in under a tenth of a second.

### The engine tests

The engine tests run 168 cases, each on a fresh engine on SQLite, in about a second. They try
these inputs for each property:

| Property | Inputs |
| --- | --- |
| First | five merge steps, three hand-offs, auto-merge at the hand-off and at the look, a forked job, and a job started `on_pr` before and after the job that started it merged |
| Second | each run kind, three pipelines, four hand-offs and three forge heads |
| Third | the head that the merge step saw, the head at the look, a failed check or a conflict, and auto-merge at the look |

### What the search leaves out

The search's forge cannot run a check again. A cancelled check fails as any other check does, and
no watch starts with a flaky check to run again. A check that runs again leaves the merge to the
same looks. It counts as running until the forge shows its new run, which must pass at the watch's
head. `rerun_test.go` checks this, and `diagnosis_test.go` checks it through `Complete` and
`lookAt`.

The search leaves out these cases:

- transient forge errors, which return the watch for the next look
- a merge queue, which takes the merge and answers later (`merge_queue_test.go` checks this)
- the checks that the base branch requires, which must run before a merge (`watch_test.go` checks
  this)
- whether the person that the job acts for can still write. `guardedPull` asks this before a merge, a
  branch update and a rerun of a check (`access_test.go` checks the merge). It never asks who pushed
  a commit.
- a pull request that a person merges or closes, which ends the watch
- a custom base branch, which changes only messages

The search also leaves out what a failed check printed (`CheckOutput`). The engine reads it for the
run's prompt, after the look offered the fix run. A failure to read it there changes nothing else.
A look also reads it before it runs a flaky check again, and the search has no such look.

The search checks the third property only on watches that name a head. The control plane names
the merge gate run's head in every watch that it starts, and the engine test checks that.

### What the search trusts

The search takes the forge's word for each head's parents, and for which commits are on the base
branch. `Parents` and `OnBase` read these, and the adapters' tests check them against real
commits. The search also takes the pull request's diff, which `Diff` reads, as the diff at the
head that the forge reports.

A person's push takes one of two forms:

- A commit on top of the branch that leaves the diff as it was, as an empty commit does. Only its
  parents show it.
- A merge of the old head and the base with edits of their own. Only the diff shows it.

Either rule catches a push that changes both.
