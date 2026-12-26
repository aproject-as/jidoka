# Run API

The run API lets any system start and follow jobs with a few HTTP calls: a tracker, a webhook, a
cron job or `curl`. The API is defined once, in [`api/tsune/v1/`](../api/tsune/v1), as protobuf
services served over [Connect](https://connectrpc.com/docs/protocol/). Connect speaks plain HTTP
and JSON, so you need no client library. The `.proto` files are the full reference: every field
says what it means and when it is empty.

## Make a call

1. Create a token with `tsune token create`. Its scope decides what it can do, as
   [Access](#access) says.
2. Set `TSUNE_URL` to the control plane's address and `TSUNE_TOKEN` to the token. The examples
   on this page use both.
3. Send the request to `$TSUNE_URL/api/tsune.v1.<Service>/<Method>`, with
   `Authorization: Bearer $TSUNE_TOKEN`. [Requests and answers](#requests-and-answers) gives
   the format.

## Start a job

`tsune.v1.JobService/CreateJob` starts a job on a connected repository, from a prompt or from
an issue. [CreateJob fields](#createjob-fields) lists what the request can hold.

```sh
curl -sS -X POST "$TSUNE_URL/api/tsune.v1.JobService/CreateJob" \
  -H "Authorization: Bearer $TSUNE_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "key": "linear:ENG-142",
    "repository": "owner/name",
    "pipeline": "deploy",
    "inputs": {"environment": "staging"},
    "prompt": "Deploy the latest release to staging."
  }'
```

<!-- tsune.v1.JobService/CreateJob request -->
```json
{
  "key": "linear:ENG-142",
  "repository": "owner/name",
  "pipeline": "deploy",
  "inputs": {"environment": "staging"},
  "prompt": "Deploy the latest release to staging."
}
```

The response is the job, and whether this call created it. A repeated key answers with the first
job and `created` false.

<!-- tsune.v1.JobService/CreateJob response -->
```json
{
  "job": {
    "id": "j_cc205867de0efc0e",
    "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e",
    "title": "Deploy the latest release to staging.",
    "state": "JOB_STATE_QUEUED",
    "group": "JOB_GROUP_WORKING",
    "repository": "owner/name",
    "pipeline": "deploy",
    "inputs": {"environment": "staging"},
    "source": "api",
    "createdBy": "ci",
    "createdAt": "2026-11-22T15:00:00Z",
    "updatedAt": "2026-11-22T15:00:00Z"
  },
  "created": true
}
```

## Find jobs

`tsune.v1.JobService/ListJobs` lists jobs, newest first. Every field of its request is an
optional filter, as [ListJobs filters](#listjobs-filters) says.

```sh
curl -sS -G "$TSUNE_URL/api/tsune.v1.JobService/ListJobs" \
  -H "Authorization: Bearer $TSUNE_TOKEN" \
  --data-urlencode "connect=v1" --data-urlencode "encoding=json" \
  --data-urlencode 'message={"states": ["JOB_STATE_WAITING", "JOB_STATE_FAILED"], "limit": 20}'
```

<!-- tsune.v1.JobService/ListJobs request -->
```json
{
  "states": ["JOB_STATE_WAITING", "JOB_STATE_FAILED"],
  "sort": "JOB_SORT_UPDATED",
  "limit": 20
}
```

<!-- tsune.v1.JobService/ListJobs response -->
```json
{
  "jobs": [
    {
      "id": "j_cc205867de0efc0e",
      "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e",
      "title": "Deploy the latest release to staging.",
      "state": "JOB_STATE_WAITING",
      "group": "JOB_GROUP_NEEDS_PERSON",
      "repository": "owner/name",
      "pipeline": "deploy",
      "source": "trigger",
      "createdBy": "trigger",
      "createdAt": "2026-11-22T15:00:00Z",
      "updatedAt": "2026-11-22T15:02:00Z",
      "waitingSince": "2026-11-22T15:02:00Z",
      "gate": {
        "runId": "run_4a7d1ed414474e40",
        "step": "approve-production",
        "message": "Promote to production?",
        "waitingSince": "2026-11-22T15:02:00Z"
      },
      "parentId": "j_aa104756cd9deb0d"
    }
  ],
  "total": 1,
  "limit": 20,
  "counts": {"waiting": 1, "needsPerson": 1},
  "sources": ["api", "trigger"]
}
```

## Read a job

`tsune.v1.JobService/GetJob` returns one job with everything about it. That is its history, its
runs with the result of each step, and the jobs it started (`children`). It also gives the
pipeline's steps, how far the job is in them (`progress`), and what keeps a queued run from starting.

```sh
curl -sS -G "$TSUNE_URL/api/tsune.v1.JobService/GetJob" \
  -H "Authorization: Bearer $TSUNE_TOKEN" \
  --data-urlencode "connect=v1" --data-urlencode "encoding=json" \
  --data-urlencode 'message={"jobId": "j_cc205867de0efc0e"}'
```

<!-- tsune.v1.JobService/GetJob request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- tsune.v1.JobService/GetJob response -->
```json
{
  "job": {
    "id": "j_cc205867de0efc0e",
    "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e",
    "title": "Deploy the latest release to staging.",
    "state": "JOB_STATE_PR_READY",
    "group": "JOB_GROUP_WORKING",
    "repository": "owner/name",
    "pipeline": "deploy",
    "source": "api",
    "createdBy": "ci",
    "createdAt": "2026-11-22T15:00:00Z",
    "updatedAt": "2026-11-22T15:09:00Z",
    "pullRequest": {
      "number": 31,
      "state": "PULL_REQUEST_STATE_OPEN",
      "url": "https://github.com/owner/name/pull/31",
      "waitsForChecks": true
    },
    "mergeGate": {
      "decision": "MERGE_DECISION_APPROVE",
      "risk": "MERGE_RISK_LOW",
      "reason": "Only the staging manifest changed."
    }
  },
  "history": [
    {"id": "1", "kind": "HISTORY_KIND_REQUEST", "author": "ci", "body": "Deploy the latest release to staging.", "createdAt": "2026-11-22T15:00:00Z"}
  ],
  "runs": [
    {
      "id": "r_5d2b1e90",
      "state": "RUN_STATE_SUCCEEDED",
      "harness": "claude",
      "runner": "build-box",
      "tokens": 18204,
      "costUsd": 0.42,
      "report": {"outcome": "pr_ready", "summary": "Deployed 1.8.0 to staging."},
      "steps": [
        {"name": "checkout", "kind": "STEP_KIND_COMMAND", "state": "STEP_STATE_SUCCEEDED", "duration": "3.2s"},
        {"name": "implement", "kind": "STEP_KIND_COMMAND", "state": "STEP_STATE_SUCCEEDED", "duration": "212s", "agents": [{"name": "implementer", "options": {"harness": "claude"}}]}
      ],
      "startedAt": "2026-11-22T15:00:30Z",
      "endedAt": "2026-11-22T15:08:50Z"
    }
  ],
  "figures": {"tokens": 18204, "costUsd": 0.42, "elapsed": "500s"},
  "steps": [
    {"name": "checkout"},
    {"name": "implement", "agents": [{"name": "implementer", "options": {"harness": "claude"}}]}
  ],
  "progress": [
    {"name": "checkout", "state": "STEP_STATE_SUCCEEDED", "startedAt": "2026-11-22T15:00:31Z", "duration": "3.2s", "runId": "r_5d2b1e90"},
    {"name": "implement", "state": "STEP_STATE_SUCCEEDED", "startedAt": "2026-11-22T15:00:35Z", "duration": "212s", "runId": "r_5d2b1e90"}
  ]
}
```

[Job states](#job-states) says what each `state` means, and [Job sources](#job-sources) says what
each `source` means.

`progress` says how far the job is in the steps of its pipeline, in order, also while a run works. So
you need no run events to show the steps. The `steps` of a run stay empty until that run ends.

- `progress` joins the runs since the job last started from its first step. The latest merge gate run
  replaces an earlier one.
- At most one step is `STEP_STATE_RUNNING`, and that step works now. It has a `startedAt` and no
  `duration`.
- A step that the working run passed is `STEP_STATE_SUCCEEDED`. It has no times until the run ends.
- A step that did not start is `STEP_STATE_PENDING` while the job works or waits, or while its last run
  still works. After that, it is `STEP_STATE_SKIPPED`.
- If the runner of a run was lost and reported no results, the steps that the run started are
  `STEP_STATE_UNKNOWN`. The step where the runner was lost keeps its `startedAt`.
- A gate shows the decision that Tsune recorded for it: `STEP_STATE_APPROVED`, `STEP_STATE_DENIED` or
  `STEP_STATE_TIMED_OUT`. It keeps the decision until a later run does the gate again. A gate that a person
  sent back counts as not started. If the job was cancelled before anyone decided, the gate is
  `STEP_STATE_CANCELLED`. A gate that waits, or that is decided, has no `startedAt`.
- `runId` is the run that the state comes from. Give it to [`GetRunOutput`](#read-a-runs-output) to read
  the output of the step. A gate has the run that stopped at it, also after an approval or a denial. A step
  that is pending or skipped has no `runId`.
- `checkout` has the `runId` of the run whose state it shows. If a later run checks out again and
  passes, `checkout` keeps the state and the `runId` of the earlier run.
- If a run had a step that the pipeline no longer has, the steps that the runs reported come first. While
  a run is queued or works, the other steps of the pipeline follow.
- `error` says why a step failed. It can hold the last line that a failed command printed, with secrets
  masked. The `steps` of a run have the same text.

The `steps` of each job in `children` follow the same rules, but have no `startedAt`.

## Find the jobs behind commits

`tsune.v1.JobService/FindJobsByCommit` finds the jobs whose merged pull requests brought commits
into a repository. Send from 1 to 100 full commit SHAs. `git blame --porcelain` names the commit of
each line, so the answer says which job a line came from.
[`tsune blame`](blame.md) does both steps.

<!-- tsune.v1.JobService/FindJobsByCommit request -->
```json
{
  "repository": "owner/name",
  "commits": ["9b8d0e8f4cda68fb2bba617dcd9176dd1245f120", "42044593c4adacb67c657284dbd9323fbe838716"]
}
```

<!-- tsune.v1.JobService/FindJobsByCommit response -->
```json
{
  "commits": [
    {
      "commit": "9b8d0e8f4cda68fb2bba617dcd9176dd1245f120",
      "pullRequests": [{"jobId": "j_cc205867de0efc0e", "number": 31, "url": "https://github.com/owner/name/pull/31"}]
    },
    {"commit": "42044593c4adacb67c657284dbd9323fbe838716"}
  ],
  "jobs": [
    {
      "job": {
        "id": "j_cc205867de0efc0e",
        "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e",
        "title": "Retry a failed upload",
        "state": "JOB_STATE_DONE",
        "group": "JOB_GROUP_ENDED",
        "repository": "owner/name",
        "pipeline": "default",
        "createdBy": "ana",
        "createdAt": "2026-11-22T15:00:00Z"
      },
      "request": "Retry a failed upload three times before the job fails.",
      "agents": [{"name": "implementer", "options": {"harness": "claude", "model": "opus"}}],
      "route": {"playbook": "bug-fix", "playbookTitle": "Bug fix", "reason": "The upload fails on a slow line."},
      "costUsd": 1.92,
      "url": "https://tsune.example.com/#/jobs/j_cc205867de0efc0e"
    }
  ]
}
```

A commit with no `pullRequests` came from no job that Tsune knows. That does not say that a person
wrote it. [Lines with no job](blame.md#lines-with-no-job) gives the reasons.

The call fails with `not_found` when the repository has no job that the caller can read. It fails
with `unavailable` when the forge does not answer.

## Read a run's output

`tsune.v1.RunService/ListRunEvents` returns what a run printed and did, up to 128 events at a
time. Output is in `data`, as base64 text in JSON. Take the run ID from the `runs` of
`JobService/GetJob`.

1. Call `ListRunEvents` with the run ID and `afterCursor` 0.
2. Pass the `nextCursor` of each page as the `afterCursor` of the next call. Stop when a page
   comes back empty.

<!-- tsune.v1.RunService/ListRunEvents request -->
```json
{"runId": "r_5d2b1e90", "afterCursor": 0}
```

<!-- tsune.v1.RunService/ListRunEvents response -->
```json
{
  "events": [
    {"sequence": 1, "time": "2026-11-22T15:00:31Z", "type": "step.started", "message": "name=checkout"},
    {"sequence": 2, "time": "2026-11-22T15:00:32Z", "type": "process.output", "stream": "stdout", "data": "Q2xvbmluZyBpbnRvICd3b3JrJy4uLgo="}
  ],
  "nextCursor": 2
}
```

`tsune.v1.RunService/GetRunOutput` returns the same output as text. It decodes the output, joins
it, and splits it by the step that printed it. `step` keeps the output of one step. While `hasMore`
is true, call it again with `nextCursor`.

With no `maxBytes`, a page takes no further event that would put it over 32768 bytes. But it always
gives its first event whole, up to 131072 bytes. If you set `maxBytes`, from 1 to 131072, no page is
longer than that. An event that is longer is then cut, and no page has the rest. `truncated` is true
on a page with a cut event.

A byte that is not UTF-8 becomes U+FFFD in this text. `ListRunEvents` returns the bytes that the
run printed. If a page ends inside a character, it leaves out the start of that character. The next
page then has all of it.

<!-- tsune.v1.RunService/GetRunOutput request -->
```json
{"runId": "r_5d2b1e90", "afterCursor": 0}
```

<!-- tsune.v1.RunService/GetRunOutput response -->
```json
{
  "runState": "RUN_STATE_RUNNING",
  "output": "Cloning into 'work'...\n",
  "steps": [{"name": "checkout", "output": "Cloning into 'work'...\n"}],
  "nextCursor": 2,
  "hasMore": false,
  "truncated": false
}
```

## Apply a saved patch

A run that could not push its change saves it as a patch, and the run has `hasPatch`.
`tsune.v1.RunService/GetRunPatch` returns the patch, ready for `git am`. A step wrote this patch, and
Tsune does not check it. To see what a person approves at a gate, read `GetGateChange`.

<!-- tsune.v1.RunService/GetRunPatch request -->
```json
{"runId": "r_5d2b1e90"}
```

<!-- tsune.v1.RunService/GetRunPatch response -->
```json
{"patch": "RnJvbSA3ZjNhMQo=", "fileName": "j_cc205867de0efc0e.patch"}
```

To apply the patch to your clone, run this in it:

```sh
curl -sS "$TSUNE_URL/api/tsune.v1.RunService/GetRunPatch" \
  -H "Authorization: Bearer $TSUNE_TOKEN" -H "Content-Type: application/json" \
  -d '{"runId": "r_5d2b1e90"}' | jq -r .patch | base64 -d | git am
```

## Watch one job live

`tsune.v1.JobService/WatchJob` streams one job's event log, and names each of its runs that
changes. It is a server stream, as [Streams](#streams) says.

1. Open the stream with the job's ID. Leave `sinceSeq` out to start from now, or send `0` for the
   whole log.
2. Keep the `seq` of the last message that you read.
3. When the stream ends, open it again with that `seq` as `sinceSeq`. You then miss no event and
   see none twice.
4. When a message has a `runId`, read that run's new output with `ListRunEvents`.

```sh
printf '\0\0\0\0\x1e{"jobId":"j_cc205867de0efc0e"}' | curl -sSN "$TSUNE_URL/api/tsune.v1.JobService/WatchJob" \
  -H "Authorization: Bearer $TSUNE_TOKEN" -H "Content-Type: application/connect+json" --data-binary @-
```

<!-- tsune.v1.JobService/WatchJob request -->
```json
{"jobId": "j_cc205867de0efc0e", "sinceSeq": "3"}
```

<!-- tsune.v1.JobService/WatchJob response -->
```json
{
  "seq": "4",
  "event": {
    "seq": "4",
    "type": "gate.approved",
    "version": 1,
    "actor": "ada",
    "at": "2026-11-22T15:04:10Z",
    "body": "{\"from\":\"waiting\",\"to\":\"working\",\"step\":\"review\",\"next_step\":\"publish\"}"
  }
}
```

## Watch every job live

`tsune.v1.JobService/WatchJobs` streams the ID of each job that changes. It does not stream a
run's output.

1. Open the stream with an empty request.
2. Wait for the first message, which is empty and says that the stream watches for changes.
3. Read the jobs that you show. You then miss no change.
4. When a message names a job, read that job again.

<!-- tsune.v1.JobService/WatchJobs request -->
```json
{}
```

<!-- tsune.v1.JobService/WatchJobs response -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

## Decide a gate

A job pauses only at a `gate:` step in its pipeline, because steps run headless and never stop
to ask a question. `tsune.v1.JobService/ApproveGate` lets a job that waits at a gate carry on
from the step after the gate. `tsune.v1.JobService/DenyGate` ends the job.
`tsune.v1.JobService/SendBackGate` [sends the job back](#send-a-job-back) to an earlier step.

An approval and a denial take an optional `reason`, which the web app shows beside the decision. Tsune trims it, and
it can hold at most 1024 bytes. Each answers with the job.

Both also take an optional `runId`. Send the `runId` of the `gate` that you read in `GetJob` or
`ListJobs`. Then the decision counts only while the job waits at that gate. Without `runId`, the
decision is about the gate where the job waits now. The job can reach its next gate after you read the
first one. So a program that shows a gate to a person must send it.

```sh
curl -sS -X POST "$TSUNE_URL/api/tsune.v1.JobService/ApproveGate" \
  -H "Authorization: Bearer $TSUNE_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"jobId": "j_cc205867de0efc0e", "reason": "Smoke tests look good.", "runId": "run_4a7d1ed414474e40"}'
```

<!-- tsune.v1.JobService/ApproveGate request -->
```json
{"jobId": "j_cc205867de0efc0e", "reason": "Smoke tests look good.", "runId": "run_4a7d1ed414474e40"}
```

<!-- tsune.v1.JobService/ApproveGate response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_RUNNING", "group": "JOB_GROUP_WORKING", "repository": "owner/name", "pipeline": "deploy", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e"}}
```

<!-- tsune.v1.JobService/DenyGate request -->
```json
{"jobId": "j_cc205867de0efc0e", "reason": "Not before the freeze ends.", "runId": "run_4a7d1ed414474e40"}
```

<!-- tsune.v1.JobService/DenyGate response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_CANCELLED", "group": "JOB_GROUP_ENDED", "repository": "owner/name", "pipeline": "deploy", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e"}}
```

Both fail with `failed_precondition` when the job is not `JOB_STATE_WAITING`, or when it waits at the
gate of another run than `runId`. A decision that fails changes nothing. `ApproveGate` also fails with
`failed_precondition` when the gate's step is no longer in the pipeline.

### Send a job back

`tsune.v1.JobService/GetGateChange` returns what the job changed so far, while it waits at a gate.
`commits` has the files of each commit, and `uncommitted` has the files not committed. Each line of
a hunk starts with its mark in the diff: a space, `+` or `-`.

- A commit that changes no file has no `files`.
- A merge has `parents` in place of `files`. Each has the `sha` of a parent, and the files that the merge
  changes against it. When the parent is a commit of the base branch, as the `checkout` step found it,
  `baseBranch` has the name of that branch.
- `start` is there only when the work does not start from the tip of the base branch. It has the
  `baseBranch`, the `sha` where the work starts, and how many commits it is `behind`. A shallow
  clone can have too little history to count them, and then there is no `behind`. Without a `sha`, the
  work has no history in common with that branch.
- `noRepository` is `true` when the workspace has no Git repository. The response then has no `commits` and
  no `uncommitted`, also when the job wrote files.

[What a gate shows](gates.md#what-a-gate-shows) says how to read them.

<!-- tsune.v1.JobService/GetGateChange request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- tsune.v1.JobService/GetGateChange response -->
```json
{
  "runId": "run_4a7d1ed414474e40",
  "commits": [{
    "sha": "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d",
    "subject": "Load the config once",
    "files": [{"path": "config.go", "kind": "FILE_CHANGE_KIND_MODIFIED", "hunks": [{"oldStart": 10, "newStart": 10, "lines": [" data, err := read()", "-return err", "+return parse(data)"]}]}]
  }]
}
```

`SendBackGate` takes a `message`, `comments` on lines, or both. The job runs again from the step
that `sendBackTo` of its gate names in `GetJob`. The next prompt quotes the code of each line.

- `runId` is the `runId` of the change that you read. Comments need it.
- `commit` is the `sha` of the commit that shows the line. Leave it out for a file not committed.
- `parent` is the `sha` of the parent whose files show the line. Only a merge needs it.
- `line` is a number after the change. For a removed line, set `side` to `DIFF_SIDE_OLD` and give
  the number before the change.
- A message or a comment can hold at most 4096 bytes. One call takes at most 50 comments.

<!-- tsune.v1.JobService/SendBackGate request -->
```json
{
  "jobId": "j_cc205867de0efc0e",
  "message": "Close, with one thing to fix.",
  "runId": "run_4a7d1ed414474e40",
  "comments": [{"commit": "1a2b3c4d5e6f7a8b9c0d1a2b3c4d5e6f7a8b9c0d", "path": "config.go", "line": 11, "body": "Wrap this error."}]
}
```

<!-- tsune.v1.JobService/SendBackGate response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Load the config once at startup.", "state": "JOB_STATE_QUEUED", "group": "JOB_GROUP_WORKING", "repository": "owner/name", "pipeline": "reviewed", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e"}}
```

A comment on a line that the change does not show fails with `invalid_argument`. The call fails with
`failed_precondition` when the job is not `JOB_STATE_WAITING`, or its gate has no step to go back to.
It also fails so when the job ran again after you read the change.

## Merge a held pull request

`tsune.v1.JobService/MergePullRequest` merges a job's pull request that waits for a person. Such
a job is `JOB_STATE_PR_READY` without `pullRequest.waitsForChecks`, and a merge gate judged its
pull request. The `hold` of `GetJob` says why the pull request waits.

<!-- tsune.v1.JobService/MergePullRequest request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- tsune.v1.JobService/MergePullRequest response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Drop the legacy region column.", "state": "JOB_STATE_PR_READY", "group": "JOB_GROUP_NEEDS_PERSON", "repository": "owner/name", "pipeline": "default", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e", "pullRequest": {"number": 42, "state": "PULL_REQUEST_STATE_OPEN", "url": "https://github.com/owner/name/pull/42"}}}
```

Tsune merges with its own token, at the head commit that the merge gate judged. The forge's
rules apply to this merge as to any merge that Tsune makes. The job's history, a comment on the
pull request and `pullRequest.mergedBy` say who merged it.

The answer is the job, still in review. The job ends `JOB_STATE_DONE` once Tsune sees the merge,
as after a merge on the forge. The call fails with `failed_precondition` in these cases, and with
`unavailable` when Tsune cannot reach the forge:

- The pull request does not wait for a person.
- No merge gate judged it.
- Someone pushed commits after the merge gate judged it.
- The forge refuses the merge. Its reason follows the code.

## Cancel a job

`tsune.v1.JobService/CancelJob` stops an active job, or a job that holds a pull
request for review. The pull request stays open. The call fails with `failed_precondition` for a
job that ended.

**Caution:** If the pull request is in the merge queue of the forge, remove it from the queue on the
forge too. The cancel leaves it there, so the forge can still merge it.

<!-- tsune.v1.JobService/CancelJob request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- tsune.v1.JobService/CancelJob response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_CANCELLED", "group": "JOB_GROUP_ENDED", "repository": "owner/name", "pipeline": "deploy", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e"}}
```

## Run a job again

`tsune.v1.JobService/RerunJob` runs a job that ended again, on the same branch. It fails with
`failed_precondition` while the job is `JOB_STATE_QUEUED`, `JOB_STATE_RUNNING` or
`JOB_STATE_WAITING`.

- **From a step.** With `fromStep`, the run carries on from that step of the latest run. It
  starts in the workspace that the run saved when it failed, and the failed run has
  `hasCheckpoint`. The step must come after `checkout`, and not after the step that failed.
  If the step that failed is no longer in the pipeline, use a full rerun.
  A run saves no checkpoint when its change is over 4 MiB, adds what looks like a secret or
  [cannot be restored](gates.md#when-a-job-fails-at-a-gate).
- **With a held push.** A job whose push the [push guard](push-guard.md) held has a
  `heldPush`, with the `step` and its `findings`. Send that step as `fromStep` and set
  `allowHeldPush`. The run then pushes the change, and the job records who allowed it.
- **Without a held push.** `allowHeldPush` fails with `invalid_argument` where no push was held.

<!-- tsune.v1.JobService/RerunJob request -->
```json
{"jobId": "j_cc205867de0efc0e", "fromStep": "implement"}
```

<!-- tsune.v1.JobService/RerunJob response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_QUEUED", "group": "JOB_GROUP_WORKING", "repository": "owner/name", "pipeline": "deploy", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e"}}
```

## Fork a job

`tsune.v1.JobService/ForkJob` starts a new job that tries the work of another job another way. The
forked job has its own branch, which starts from the commit that the first job started from. The
first job keeps its branch and its pull request.

- **What you change.** Send a `prompt`, or `options` with a `harness`, a `model`, an `effort` or an
  `advisor`. A field or an option that is empty keeps the value of the first job. A different
  `harness` also clears the model, the effort and the advisor of the first job.
- **What stays the same.** The forked job has the pipeline, the inputs, the labels, the base branch
  and the budget of the first job. It runs with the factory as it is now.
- **What it does not take.** The forked job has no issue and no parent, and starts none of the
  first job's later linked jobs. It counts toward the limits of its project as any job does.
- **Its merge.** Tsune never merges the pull request of a forked job by itself
  ([Merge rules](merging.md#merge-rules)).

The `key` works as in [CreateJob](#createjob-fields). A second call with the same `jobId` and `key`
returns the same forked job.

The call fails with `failed_precondition` for an eval job. It also fails so while Tsune does not
know the commit that the job started from. Tsune knows it after the first run that got past its
checkout ends. `GetJob` then gives it as `startCommit`.

<!-- tsune.v1.JobService/ForkJob request -->
```json
{"key": "fork-codex-1", "jobId": "j_cc205867de0efc0e", "options": {"harness": "codex", "model": "gpt-5"}}
```

<!-- tsune.v1.JobService/ForkJob response -->
```json
{"job": {"id": "j_7f31b2ad90c4e855", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_QUEUED", "group": "JOB_GROUP_WORKING", "repository": "owner/name", "pipeline": "deploy", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e", "options": {"harness": "codex", "model": "gpt-5"}, "forkedFrom": "j_cc205867de0efc0e"}, "created": true}
```

`GetJob` compares a job with its forks in `compared`. The list holds the job that it was forked
from, the job itself, and the jobs forked from it. Each entry gives the job, its `figures`, the
size of its `change`, and the `checks` of its open pull request.

## Reply to a job

`tsune.v1.JobService/ReplyJob` adds a note from the caller to a job's log, and the job's next
run reads it. A reply never stops a run.

- A job with no active run runs again at once, on the same branch.
- A job that is `JOB_STATE_QUEUED`, `JOB_STATE_RUNNING` or `JOB_STATE_WAITING` keeps the note for
  its next run. When the active run ends, the job runs again instead of ending.
- Several notes sent during one run lead to one more run.

The call fails with `invalid_argument` for an empty message or one over 4096 bytes. It fails with
`failed_precondition` for an eval job.

<!-- tsune.v1.JobService/ReplyJob request -->
```json
{"jobId": "j_cc205867de0efc0e", "message": "Keep the old endpoint as an alias for one release."}
```

<!-- tsune.v1.JobService/ReplyJob response -->
```json
{"job": {"id": "j_cc205867de0efc0e", "title": "Deploy the latest release to staging.", "state": "JOB_STATE_RUNNING", "group": "JOB_GROUP_WORKING", "repository": "owner/name", "pipeline": "deploy", "serverId": "4f9c2b7e81d3a5069c1e8f24b6a07d5e"}}
```

## Delete a job

`tsune.v1.JobService/DeleteJob` removes a job with its runs, saved patches, logs and
history for good. It needs a full-scope token. It does not change the pull request of the job.

The call fails with `failed_precondition` in these cases:

- **The job works or waits at a gate.** Its state is `JOB_STATE_QUEUED`, `JOB_STATE_RUNNING` or
  `JOB_STATE_WAITING`. [Cancel the job](#cancel-a-job) first.
- **Tsune will still merge the pull request.** The state is `JOB_STATE_PR_READY`, and
  `pullRequest.waitsForChecks` is true. [Cancel the job](#cancel-a-job) first. If the pull request is in
  the merge queue of the forge, remove it there before you delete the job.
- **A run of the job is still active.** After a cancel, the runner needs a moment to stop the work.
  Try again soon.

If the pull request waits for a person, you can delete the job with no cancel. Tsune then no longer
follows the pull request.

<!-- tsune.v1.JobService/DeleteJob request -->
```json
{"jobId": "j_cc205867de0efc0e"}
```

<!-- tsune.v1.JobService/DeleteJob response -->
```json
{}
```

## Requests and answers

A procedure is at `$TSUNE_URL/api/tsune.v1.<Service>/<Method>`.

| Call | Method | Message |
| --- | --- | --- |
| A call that changes something | `POST`, with `Content-Type: application/json` | The request message, as the body |
| A call that only reads | `POST` as above, or `GET` | For a `GET`, the request message in the `message` query parameter |

The JSON is [protobuf JSON](https://protobuf.dev/programming-guides/json/):

- Field names are in `camelCase`.
- Enums are their names, such as `"JOB_STATE_WAITING"`.
- Times are RFC 3339 text.
- Durations are seconds, such as `"12.5s"`.

## Errors

A call that fails answers with an HTTP status and `{"code": "...", "message": "..."}`. These are
the codes that you will meet:

| Code | HTTP status | Meaning |
| --- | --- | --- |
| `unauthenticated` | 401 | No valid token or session |
| `permission_denied` | 403 | The token's scope or role cannot do this, as [Access](#access) says. Or the forge account linked to the token's owner cannot write to the repository |
| `invalid_argument` | 400 | The request is not valid: a missing key, a repository that is not connected, an unknown pipeline, or a missing or undeclared pipeline input |
| `not_found` | 404 | No job, run or automation has that ID or name. Or it is of a repository that the forge account linked to the token's owner cannot read |
| `failed_precondition` | 400 | The job is not in a state that allows this, such as cancelling a job that ended |
| `permission_denied`, with `cross-origin request blocked` | 403 | A browser sent the call from a page of another origin. The API refuses it, reads included, also with a valid token |
| `unknown`, with `misdirected request` | 421 | The URL of the call names a host that the control plane does not answer to. [Host names](#host-names) lists the names that work |

A [stream](#streams), and each call over gRPC or gRPC-Web, answers with the HTTP status 200, also when
Tsune refuses the token. The code and the message are then in the last frame, the headers or the
trailers, as the protocol says. A client library reads them for you. This does not hold for the last
two rows of the table. They have their own HTTP status in each protocol.

## Host names

The host in `TSUNE_URL` must be one that the control plane answers to:

| The control plane | A call with a token works at |
| --- | --- |
| Listens on loopback | `localhost`, `127.0.0.1`, `[::1]` and the host of `server.public_url` |
| Listens beyond loopback, with `server.public_url` | The name in `server.public_url`, `localhost`, `127.0.0.1`, `[::1]` and any IP address that reaches it |
| Listens beyond loopback, without `server.public_url` | Any name. This needs `auth.allow_token_only_public` |

The same rule holds for a [runner](runners.md#the-address-of-the-control-plane). `GetServer` needs no
token, and works at the same names.

## Access

Every call needs a token from `tsune token create`, sent as
`Authorization: Bearer $TSUNE_TOKEN`, or the web app's sign-in cookie.

| Token or user | What it can do |
| --- | --- |
| `read` token, or a `viewer` user | Read only |
| `run` token | Read, and start, stop and decide jobs |
| Full-scope token | Everything, deleting jobs included |

Every route needs `Authorization: Bearer <token>` or the sign-in cookie, except these:

- `GET /healthz`, which answers `{"ok":true}` and gives no version
- `ServerService/GetServer`, which gives the [API revision](../GLOSSARY.md) of the server and the
  oldest one that it accepts from a client
- `IdentityService/GetAuthStatus`
- `GET /auth/github/start` and `GET /auth/github/callback`
- `IdentityService/PrepareInvite` and `IdentityService/SignIn`
- the web app's static assets

## CreateJob fields

| Field | Meaning |
| --- | --- |
| `key` | Your ID for the request, at most 200 bytes. A retry with the same key and the same kind of work (a `prompt` or an `issue_number`) returns the same job, so retries are safe |
| `repository` | A connected repository, as `owner/name`. It is in `github.repositories`, or added on Settings → Projects |
| `pipeline` | Optional. A pipeline in the factory. Without one, the job uses `default_pipeline`. That pipeline clones the repository, implements the change, opens one pull request, runs `merge-gate`, and merges when the project's `auto_merge` is on |
| `baseBranch` | Optional. The branch to fork `tsune/<job-id>` from and to open the pull request against, such as `develop` or `release/1.2`. Without one, the repository's default branch. An invalid git branch name is `invalid_argument` |
| `inputs` | Optional. String values for the [pipeline's inputs](pipelines.md#pipeline-inputs). A missing required input, an undeclared name, or a value over 1024 bytes is `invalid_argument`. `repo` is not an input: name the repository in `repository` |
| `options` | Optional. How the job's agents run, in place of the pipeline's options, such as `{"harness": "claude", "effort": "high"}`. The keys are `harness`, `model`, and [`effort` and `advisor`](agents-and-skills.md#effort-and-advisor). An option that an agent's harness does not take is `invalid_argument` |
| `runsOn` | Optional. Runner labels, such as `["macos", "arm64"]`, that a runner must advertise to take the job's runs. They add to the pipeline's `runs_on` |
| `title` | Optional. The job's title. Without one, the first line of the prompt, or the issue's title |
| `prompt` or `issueNumber` | The work: what to do, or the issue of the repository to work on. Send exactly one. A job on an issue opens a pull request that ends with `Closes #<issue>`. The forge then links the issue, and closes it when the pull request merges into the default branch |

## ListJobs filters

| Field | Meaning |
| --- | --- |
| `repository` | Only jobs of this repository |
| `source` | Only jobs from this source, such as `"linear"`, `"api"` or `"schedule"` |
| `states` | Only jobs in these states |
| `idPrefix` | Only jobs with an ID that starts with this text: `j_` and at least 4 characters from `0-9` and `a-f`. `counts` and `sources` ignore it. If no job matches and a forge does not answer about a repository for now, the error is `unavailable`. A repository that is gone from the forge does not cause this error |
| `sort` | `JOB_SORT_UPDATED` puts the job that changed last first. The board and the inbox ignore it, because they have an order of their own |
| `limit`, `offset` | A page of the list or of the inbox. `limit` is at most 200 |
| `view` | `JOB_LIST_VIEW_BOARD` answers with every active job, and the most recent ended ones, as the web app's Jobs list does. `JOB_LIST_VIEW_INBOX` answers with [the inbox](#the-inbox) |

### The inbox

The view `JOB_LIST_VIEW_INBOX` has each job in `JOB_GROUP_NEEDS_PERSON`, and each job that failed in the last
7 days. The 7 days start at the last change of the job. The jobs that need a person come first, and the
one that waits longest is on top. After them come the failed jobs, the newest failure first. Both orders
use [`waitingSince`](#job-groups).

- The answer has the failures of everybody in the repositories that you can read. The web app shows a failure only to the person that it waits on.
- `total` is the size of the inbox, and `hasMore` says that more jobs follow the page.
- The inbox can change between two pages, so a job can come twice or be missing. Drop each ID that you
  already have, and read again from the start after a change.
- The other filters keep fewer jobs in the inbox. `counts` and `sources` are the same as without a view.

## Job states

| `state` | Meaning |
| --- | --- |
| `JOB_STATE_QUEUED` | Waiting for a runner |
| `JOB_STATE_RUNNING` | A runner holds it |
| `JOB_STATE_WAITING` | Paused at a human [approval gate](gates.md#pause-a-job-for-approval). `gate` says what it asks. Approve it to resume from the next step, or deny or cancel it |
| `JOB_STATE_PR_READY` | It opened a pull request that is not merged yet. `pullRequest.waitsForChecks` says whether Tsune merges it once its checks pass, or a person must. Tsune closes the pull request of an eval job |
| `JOB_STATE_DONE` | It finished. `pullRequest`, when set, says whether the pull request is open, merged or closed. `pullRequest.mergedBy` says who merged it, as [Who merged a pull request](#who-merged-a-pull-request) says |
| `JOB_STATE_FAILED` | It could not finish |
| `JOB_STATE_CANCELLED` | Someone cancelled or denied it, or a gate timed out |

## Job groups

`group` says what a job needs next. Tsune decides it from the state and from
`pullRequest.waitsForChecks`, and for an eval job also from `source`. Each client that uses it shows
the same groups.

| `group` | Jobs in it |
| --- | --- |
| `JOB_GROUP_NEEDS_PERSON` | The jobs at an approval gate, and those with a pull request that Tsune leaves to a person |
| `JOB_GROUP_WORKING` | The queued jobs, the running jobs, those with a pull request that waits for its checks, and the eval jobs with a pull request |
| `JOB_GROUP_FAILED` | The failed jobs |
| `JOB_GROUP_ENDED` | The done jobs and the cancelled jobs |

A failed job can still wait for a decision of a person. `heldPush` says that a person has to allow its
push, and `overBudget` says that a run went over its budget.

An eval job with a pull request needs nobody, because Tsune closes that pull request by itself. If
Tsune does not find the pull request, or the forge refuses to close it, the job stays in
`JOB_GROUP_WORKING`. The log of the control plane then says why.

`waitingSince` says since when a job in `JOB_GROUP_NEEDS_PERSON` waits, or when a job in `JOB_GROUP_FAILED`
failed. A job in another group has none.

- At a gate, it is the time when the job stopped there.
- For a pull request, it is `pullRequest.stateChangedAt`, the time when the pull request became ready. If
  Tsune waited for its checks first and then left it to a person, that wait counts too.
- For a failed job, it is the last change of the job. That is the failure, unless something changed the
  job later, such as a pull request that someone closed.

`counts.needsPerson` of `ListJobs` is the number of jobs in `JOB_GROUP_NEEDS_PERSON`. It ignores the
filter by `states`, as each count does.

## Job sources

`source` says where a job came from.

| `source` | Where the job came from |
| --- | --- |
| `web` | The web app |
| `api` | A call with a token, such as `curl` |
| `schedule` | An automation |
| `trigger` | A [`trigger:` step or `on_merge`](linked-jobs.md#triggers-and-on_merge) that started a child job |
| `github`, `linear` | An issue tracker, such as [GitHub Issues](github-issues.md) or [Linear](linear.md) |

## How it works

### Server ID

`serverId` names the server that a job belongs to, and `GetMe` gives the ID of the server that you
call. Use it to tell apart the jobs of several servers. The ID is random, and the database keeps it.
So a database keeps its ID when it moves, and a copy of a database has the same ID. Webhooks and
outbox events do not carry it.

### Pull request state

Tsune checks each open pull request on the job's branch every minute, so `pullRequest.state`
changes within about a minute of a merge or a close. Tsune stops checking after the pull request
merges or closes.

### Who merged a pull request

`pullRequest.mergedBy` is `tsune` when Tsune merged by itself. When a team member merged the
pull request from Tsune, it is their GitHub login, or their email when they have no login. Tsune
keeps the member's ID and reads their login when asked, so a renamed account shows its new login.
A merge on the forge leaves it empty. A merge from Tsune with a token that acts for no team
member leaves it empty too.

### Streams

`WatchJob` and `WatchJobs` stream changes as they happen, so a client does not have to ask again
and again. They are Connect server streams:

- The request is a `POST` with `Content-Type: application/connect+json`, and a body of one framed
  message.
- Each frame is one flag byte, the message length as four big-endian bytes, then the JSON.
- The answer is a sequence of the same frames. A frame with flag `2` ends it, and its JSON holds
  an `error` if the stream failed.
- A Connect client library frames and reads the messages for you.
- A stream can end at any time, such as when a proxy closes it. Open it again to carry on.

A stream that sent nothing for 30 seconds sends a heartbeat, `{"heartbeat": true}`, so that a
proxy does not close it as idle. A heartbeat names no change.

### What WatchJob sends

`WatchJob` sends every event after `sinceSeq` in order, each once, then each new event as Tsune
writes it. The first message has no `event` and no `runId`, and its `seq` is where the stream
starts. A message with a `runId` says that the run was queued, started, ended or printed more. A
heartbeat's `seq` is the same as the last message's.

A `sinceSeq` past the end of the log is `INVALID_ARGUMENT`. A job that someone deletes while you
watch ends the stream with `NOT_FOUND`.

### What WatchJobs sends

`WatchJobs` names a job when it is new, gets a new event, or is deleted. It also names a job when
one of its runs is queued, started or ended. Several changes to one job close together can come
as one message.

If the forge does not say whether you can read a job, the stream does not name the job. The stream
asks again every 30 seconds, and names the job when the forge says yes. It starts with the job that it
asked about longest ago. Tsune asks a forge that failed about the same repository at most once a
minute. So the name can come about a minute and a half after the forge is back.

It can take longer while other repositories hang. Each job that waits can add up to about 30 seconds.
So with many jobs in such repositories, it can take much longer than some minutes.

The stream sends nothing while it waits for the forge, also no heartbeat. One question can take 10
seconds. With one repository that hangs, the stream waits about 10 seconds in each minute, and with
several about 20 seconds. It can wait longer when jobs in several of them change at the same time.

## Keep the examples true

`internal/controlplane/run_api_docs_test.go` reads this page. Every JSON block that follows a
`<!-- tsune.v1.Service/Method request -->` or `response` comment must parse strictly into that
method's message, with no unknown field. Every method of `JobService` and `RunService` must have
both. If you rename a field in the `.proto` files, that test fails until this page follows.
