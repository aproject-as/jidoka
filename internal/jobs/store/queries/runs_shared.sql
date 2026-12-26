-- name: InsertRun :exec
INSERT INTO runs(id, job_id, kind, harness, status, resume_from_step, checkpoint_run_id, factory_snapshot, head_sha, queued_at, queue_timeout_at)
VALUES(sqlc.arg(id), sqlc.arg(job_id), sqlc.arg(kind), sqlc.arg(harness), sqlc.arg(status), sqlc.arg(resume_from_step), sqlc.arg(checkpoint_run_id), sqlc.arg(factory_snapshot), sqlc.arg(head_sha), sqlc.arg(queued_at), sqlc.narg(queue_timeout_at));

-- name: GetRun :one
SELECT id, job_id, kind, reviewer, harness, runner, status, tokens, cost, report, started_at, ended_at,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_patches WHERE run_patches.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_patch,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_checkpoints WHERE run_checkpoints.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_checkpoint,
  failed_step, resume_from_step, checkpoint_run_id, cancel_requested_at, factory_snapshot, head_sha, queued_at, queue_timeout_at, route, home_repo, home_sha
FROM runs WHERE id = sqlc.arg(id);

-- name: ListJobRuns :many
SELECT id, job_id, kind, reviewer, harness, runner, status, tokens, cost, report, started_at, ended_at,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_patches WHERE run_patches.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_patch,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_checkpoints WHERE run_checkpoints.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_checkpoint,
  failed_step, resume_from_step, checkpoint_run_id, cancel_requested_at, factory_snapshot, head_sha, queued_at, queue_timeout_at, route, home_repo, home_sha
FROM runs WHERE job_id = sqlc.arg(job_id) ORDER BY seq, id;

-- name: ListJobRunStages :many
SELECT run, name, kind, state, outcome, tokens, cost, CAST(cost_unknown AS BIGINT) AS cost_unknown, duration_millis, error, agents, started_at
FROM run_stages
WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id))
ORDER BY run, position;

-- name: ListJobReviews :many
SELECT reviews FROM runs WHERE job_id = sqlc.arg(job_id) AND reviews IS NOT NULL ORDER BY seq, id;

-- name: ListRunStages :many
-- Has the columns of ListJobRunStages, so a row of either reads the same way.
SELECT run, name, kind, state, outcome, tokens, cost, CAST(cost_unknown AS BIGINT) AS cost_unknown, duration_millis, error, agents, started_at
FROM run_stages
WHERE run = sqlc.arg(run)
ORDER BY position;

-- name: GetRunJob :one
SELECT job_id FROM runs WHERE id = sqlc.arg(id);

-- name: ClaimRun :execrows
-- Takes a queued run, and takes none when another claim got there first.
UPDATE runs SET status = sqlc.arg(status), runner = sqlc.arg(runner), lease_expires_at = sqlc.arg(lease_expires_at), started_at = sqlc.arg(started_at)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(from_status);

-- name: SetRunHome :exec
UPDATE runs SET home_repo = sqlc.arg(home_repo), home_sha = sqlc.arg(home_sha) WHERE id = sqlc.arg(id);

-- name: GetFirstRunHome :one
-- What the oldest of a job's runs that read a home repository got.
SELECT home_repo, home_sha FROM runs WHERE job_id = sqlc.arg(job_id) AND home_repo <> '' ORDER BY seq, id LIMIT 1;

-- name: RenewLease :exec
UPDATE runs SET lease_expires_at = sqlc.arg(lease_expires_at) WHERE id = sqlc.arg(id);

-- name: ListExpiredRuns :many
-- Has the columns of GetRun.
SELECT id, job_id, kind, reviewer, harness, runner, status, tokens, cost, report, started_at, ended_at,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_patches WHERE run_patches.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_patch,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_checkpoints WHERE run_checkpoints.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_checkpoint,
  failed_step, resume_from_step, checkpoint_run_id, cancel_requested_at, factory_snapshot, head_sha, queued_at, queue_timeout_at, route, home_repo, home_sha
FROM runs WHERE status = sqlc.arg(status) AND lease_expires_at <= sqlc.arg(now) ORDER BY seq, id;

-- name: ExpireRun :execrows
-- Ends a running run whose lease ran out, and none whose runner renewed it meanwhile.
UPDATE runs SET status = sqlc.arg(status), ended_at = sqlc.arg(ended_at)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(from_status) AND lease_expires_at <= sqlc.arg(now);

-- name: GetQueuedRun :one
-- Has the columns of GetRun. A job has at most one queued run.
SELECT id, job_id, kind, reviewer, harness, runner, status, tokens, cost, report, started_at, ended_at,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_patches WHERE run_patches.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_patch,
  CAST(CASE WHEN EXISTS(SELECT 1 FROM run_checkpoints WHERE run_checkpoints.run = runs.id) THEN 1 ELSE 0 END AS BIGINT) AS has_checkpoint,
  failed_step, resume_from_step, checkpoint_run_id, cancel_requested_at, factory_snapshot, head_sha, queued_at, queue_timeout_at, route, home_repo, home_sha
FROM runs WHERE job_id = sqlc.arg(job_id) AND status = sqlc.arg(status) ORDER BY seq DESC, id DESC LIMIT 1;

-- name: TimeOutQueuedRun :execrows
-- Ends a queued run whose queue timeout passed, and none that a runner claimed meanwhile.
UPDATE runs SET status = sqlc.arg(status), ended_at = sqlc.arg(ended_at)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(from_status) AND queue_timeout_at <= sqlc.arg(now);

-- name: CancelQueuedRuns :exec
UPDATE runs SET status = sqlc.arg(status), ended_at = sqlc.arg(ended_at)
WHERE job_id = sqlc.arg(job_id) AND status = sqlc.arg(from_status);

-- name: RequestRunStop :exec
UPDATE runs SET cancel_requested_at = sqlc.arg(cancel_requested_at)
WHERE job_id = sqlc.arg(job_id) AND status = sqlc.arg(status) AND cancel_requested_at IS NULL;

-- name: FinishRun :execrows
-- Ends a running run, and ends none that stopped running meanwhile.
UPDATE runs SET status = sqlc.arg(status), tokens = sqlc.arg(tokens), cost = sqlc.arg(cost), report = sqlc.arg(report), failed_step = sqlc.arg(failed_step), ended_at = sqlc.arg(ended_at),
  base_sha = sqlc.arg(base_sha), files_changed = sqlc.arg(files_changed), additions = sqlc.arg(additions), deletions = sqlc.arg(deletions),
  route = sqlc.narg(route), holdout = sqlc.narg(holdout), reviews = sqlc.narg(reviews)
WHERE id = sqlc.arg(id) AND status = sqlc.arg(from_status);

-- name: InsertPatch :exec
INSERT INTO run_patches(run, body) VALUES(sqlc.arg(run), sqlc.arg(body));

-- name: InsertCheckpoint :exec
INSERT INTO run_checkpoints(run, failed_step, head_sha, base_ref, base_sha, patch, worktree, tree, control_files, start, allowed_secrets)
VALUES(sqlc.arg(run), sqlc.arg(failed_step), sqlc.arg(head_sha), sqlc.arg(base_ref), sqlc.arg(base_sha), sqlc.arg(patch), sqlc.arg(worktree), sqlc.arg(tree), sqlc.arg(control_files), sqlc.arg(start), sqlc.arg(allowed_secrets));

-- name: InsertStage :exec
INSERT INTO run_stages(run, position, name, kind, state, outcome, tokens, cost, cost_unknown, duration_millis, error, agents, started_at)
VALUES(sqlc.arg(run), CAST(sqlc.arg(position) AS BIGINT), sqlc.arg(name), sqlc.arg(kind), sqlc.arg(state), sqlc.arg(outcome), sqlc.arg(tokens), sqlc.arg(cost), CAST(sqlc.arg(cost_unknown) AS BIGINT), sqlc.arg(duration_millis), sqlc.arg(error), sqlc.arg(agents), sqlc.arg(started_at));

-- name: GetPatch :one
SELECT body FROM run_patches WHERE run = sqlc.arg(run);

-- name: GetCheckpoint :one
SELECT failed_step, head_sha, base_ref, base_sha, patch, worktree, tree, control_files, start, allowed_secrets FROM run_checkpoints WHERE run = sqlc.arg(run);

-- name: GetLatestRun :one
SELECT id, status FROM runs WHERE job_id = sqlc.arg(job_id) ORDER BY seq DESC, id DESC LIMIT 1;

-- name: DeleteJobCheckpoints :exec
DELETE FROM run_checkpoints WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id));

-- name: DeleteJobCheckpointsExcept :exec
DELETE FROM run_checkpoints WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id) AND id <> sqlc.arg(keep));

-- name: DeleteJobRunEvents :exec
DELETE FROM run_activity_events WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id));

-- name: DeleteJobProgress :exec
DELETE FROM run_progress WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id));

-- name: DeleteJobStages :exec
DELETE FROM run_stages WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id));

-- name: DeleteJobPatches :exec
DELETE FROM run_patches WHERE run IN (SELECT id FROM runs WHERE job_id = sqlc.arg(job_id));

-- name: DeleteJobRuns :exec
DELETE FROM runs WHERE job_id = sqlc.arg(job_id);

-- name: CountActiveRuns :one
SELECT CAST(COUNT(*) AS BIGINT) FROM runs WHERE job_id = sqlc.arg(job_id) AND status IN (sqlc.arg(queued), sqlc.arg(running));

-- name: ListRunningJobs :many
SELECT DISTINCT job_id FROM runs WHERE status = sqlc.arg(status);

-- name: CountRunningOn :one
SELECT CAST(COUNT(*) AS BIGINT) FROM runs WHERE runner = sqlc.arg(runner) AND status = sqlc.arg(status);

-- name: ListSnapshotsInUse :many
SELECT DISTINCT factory_snapshot FROM runs WHERE factory_snapshot <> '' AND status IN (sqlc.arg(queued), sqlc.arg(running));

-- name: GetQueueStats :one
SELECT CAST(COUNT(*) AS BIGINT) AS waiting, CAST(COALESCE(MIN(queued_at), '') AS TEXT) AS oldest FROM runs WHERE status = sqlc.arg(status);

-- name: ListRunning :many
SELECT r.runner, r.id, r.job_id, r.kind, r.reviewer, r.started_at, p.step, p.step_started_at, p.action
FROM runs r LEFT JOIN run_progress p ON p.run = r.id
WHERE r.status = sqlc.arg(status) ORDER BY r.started_at;

-- name: GetProgress :one
SELECT step, step_started_at, action, partial FROM run_progress WHERE run = sqlc.arg(run);

-- name: UpsertProgress :exec
INSERT INTO run_progress(run, step, step_started_at, action, partial)
VALUES(sqlc.arg(run), sqlc.arg(step), sqlc.arg(step_started_at), sqlc.arg(action), sqlc.arg(partial))
ON CONFLICT(run) DO UPDATE SET step = excluded.step, step_started_at = excluded.step_started_at, action = excluded.action, partial = excluded.partial;

-- name: GetLastEventSequence :one
SELECT CAST(COALESCE(MAX(sequence), 0) AS BIGINT) AS sequence FROM run_activity_events WHERE run = sqlc.arg(run);

-- name: GetEventBody :one
SELECT body FROM run_activity_events WHERE run = sqlc.arg(run) AND sequence = sqlc.arg(sequence);

-- name: InsertEvent :exec
INSERT INTO run_activity_events(run, sequence, body) VALUES(sqlc.arg(run), sqlc.arg(sequence), sqlc.arg(body));

-- name: ListEvents :many
SELECT sequence, body FROM run_activity_events WHERE run = sqlc.arg(run) AND sequence > sqlc.arg(after) ORDER BY sequence LIMIT 128;

-- name: ReplaceEventBody :exec
UPDATE run_activity_events SET body = sqlc.arg(body) WHERE run = sqlc.arg(run) AND sequence = sqlc.arg(sequence);

-- name: MarkOutputCompacted :exec
UPDATE runs SET output_compacted = 1 WHERE id = sqlc.arg(id);

-- name: ListStepEventsUpTo :many
SELECT body FROM run_activity_events
WHERE run = sqlc.arg(run) AND sequence <= sqlc.arg(up_to) AND body LIKE '%"step.started"%'
ORDER BY sequence DESC;

-- name: ListEndedRuns :many
-- A run that reported no tokens or cost takes the sum of its stages'.
SELECT r.id, r.job_id, r.status, r.queued_at, r.started_at, r.ended_at,
  CAST(COALESCE(r.tokens, (SELECT SUM(s.tokens) FROM run_stages s WHERE s.run = r.id), 0) AS BIGINT) AS tokens,
  COALESCE(r.cost, (SELECT SUM(s.cost) FROM run_stages s WHERE s.run = r.id)) AS cost,
  EXISTS (SELECT 1 FROM run_stages s WHERE s.run = r.id AND s.cost_unknown <> 0) AS cost_unknown
FROM runs r
WHERE r.ended_at >= sqlc.arg(since)
ORDER BY r.seq, r.id;

-- name: ListEndedAgentStages :many
-- The stages of the runs ListEndedRuns lists, in the same order.
SELECT s.run, s.name, s.state, s.tokens, s.cost, CAST(s.cost_unknown AS BIGINT) AS cost_unknown, s.duration_millis, s.agents
FROM run_stages s JOIN runs r ON r.id = s.run
WHERE r.ended_at >= sqlc.arg(since) AND s.state <> sqlc.arg(skipped) AND s.agents <> ''
ORDER BY r.seq, r.id, s.position;


-- name: ListSpendSince :many
-- What the runs of each job that ended at or after a time spent, for a daily budget.
SELECT job_id, CAST(COALESCE(SUM(tokens), 0) AS BIGINT) AS tokens, CAST(COALESCE(SUM(cost), 0) AS DOUBLE PRECISION) AS cost
FROM runs WHERE ended_at >= sqlc.arg(since)
GROUP BY job_id;
