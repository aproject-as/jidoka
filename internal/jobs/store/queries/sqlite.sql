-- name: LockJob :one
-- SQLite locks the whole database for a writing transaction, so it has no row locks.
SELECT * FROM jobs WHERE id = sqlc.arg(id);

-- name: ListJobsByID :many
-- The IDs are a JSON array. The jobs come in no order.
SELECT * FROM jobs WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT)));

-- name: ListPRJobs :many
-- The jobs of a repository, named in any case, that recorded one of a JSON array of pull request
-- numbers, now or before they ran again.
SELECT * FROM jobs
WHERE LOWER(repo) = LOWER(sqlc.arg(repo))
  AND (pr_number IN (SELECT value FROM json_each(CAST(sqlc.arg(numbers) AS TEXT)))
    OR previous_pr_number IN (SELECT value FROM json_each(CAST(sqlc.arg(numbers) AS TEXT))))
ORDER BY created_at, id;

-- name: LockJobToClaim :one
-- Reads the first job of a JSON array of IDs, in the array's order. SQLite has one writer at a
-- time, so a claim never meets another's lock on a row.
SELECT jobs.* FROM jobs
JOIN json_each(CAST(sqlc.arg(ids) AS TEXT)) AS candidate ON candidate.value = jobs.id
ORDER BY candidate.key
LIMIT 1;

-- name: LockPlaces :exec
-- Takes the lock on a project's places. SQLite has one writer at a time, so a claim already holds
-- it, and two claims never count a project's places at once.
SELECT LOWER(sqlc.arg(repo));

-- name: LockJobsForPrune :many
-- Reads whether each of a JSON array of jobs is protected (the rule of ListProtectedJobs) and
-- which checkpoint it resumes from. SQLite locks the whole database for a writing transaction,
-- so it has no row locks.
SELECT id, CAST(CASE WHEN state IN (sqlc.arg(working), sqlc.arg(waiting), sqlc.arg(pr_ready)) OR gate_waiting_since IS NOT NULL OR COALESCE(gate_step, '') <> '' THEN 1 ELSE 0 END AS BIGINT) AS protected, resume_checkpoint_run
FROM jobs WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT))) ORDER BY id;

-- name: CountJobs :one
-- The jobs a filter matches. The states are a JSON array of names, which may include running
-- and queued, the working jobs that do and do not have a run running. An empty array matches
-- every state. The running jobs are a JSON array of IDs. The repos are a JSON array, which
-- counts unless every_repo is 1. An empty origin and an empty id_prefix match all.
-- The next five statements filter the same way.
SELECT CAST(COUNT(*) AS BIGINT) FROM jobs
WHERE (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT));

-- name: ListJobsNewestCreated :many
SELECT * FROM jobs
WHERE (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT))
ORDER BY created_at DESC, id DESC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT) OFFSET CAST(sqlc.arg(page_offset) AS BIGINT);

-- name: ListJobsLastUpdated :many
SELECT * FROM jobs
WHERE (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT))
ORDER BY updated_at DESC, id DESC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT) OFFSET CAST(sqlc.arg(page_offset) AS BIGINT);

-- name: ListActiveJobs :many
SELECT * FROM jobs
WHERE state IN ('working', 'waiting', 'pr_ready')
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT))
ORDER BY created_at ASC, id ASC;

-- name: CountFinishedJobs :one
SELECT CAST(COUNT(*) AS BIGINT) FROM jobs
WHERE state NOT IN ('working', 'waiting', 'pr_ready')
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT));

-- name: ListFinishedJobs :many
SELECT * FROM jobs
WHERE state NOT IN ('working', 'waiting', 'pr_ready')
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT)))
    OR (state = 'working' AND 'running' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))))
    OR (state = 'working' AND 'queued' IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))) AND id NOT IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT)))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT))
ORDER BY updated_at DESC, id DESC LIMIT CAST(sqlc.arg(page_limit) AS BIGINT);

-- name: ListInboxCandidates :many
-- The jobs that perhaps need a person, and the jobs that failed since a time. Job.InInbox decides.
SELECT * FROM jobs
WHERE (state IN ('waiting', 'pr_ready') OR (state = 'failed' AND updated_at >= CAST(sqlc.arg(failed_since) AS TEXT)))
  AND (json_array_length(CAST(sqlc.arg(states) AS TEXT)) = 0
    OR state IN (SELECT value FROM json_each(CAST(sqlc.arg(states) AS TEXT))))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
  AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
  AND (CAST(sqlc.arg(id_prefix) AS TEXT) = '' OR substr(id, 1, length(CAST(sqlc.arg(id_prefix) AS TEXT))) = CAST(sqlc.arg(id_prefix) AS TEXT));

-- name: CountJobsByState :many
-- The running jobs are a JSON array of IDs. The repos are a JSON array, which
-- counts unless every_repo is 1. An empty origin matches all.
SELECT state, CAST(COUNT(*) AS BIGINT) AS total,
  CAST(COUNT(CASE WHEN id IN (SELECT value FROM json_each(CAST(sqlc.arg(running) AS TEXT))) THEN 1 END) AS BIGINT) AS running
FROM jobs
WHERE (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT)))) AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin))
GROUP BY state;

-- name: ListShippingInState :many
-- The repos are a JSON array, which counts unless every_repo is 1. An empty
-- origin matches all.
SELECT source, shipping FROM jobs
WHERE state = sqlc.arg(state) AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT)))) AND (CAST(sqlc.arg(origin) AS TEXT) = '' OR origin = sqlc.arg(origin));

-- name: ListJobFactsByID :many
-- The IDs are a JSON array. The repos count unless every_repo is 1.
SELECT id, source, origin, repo, agent, state, created_at, updated_at, pr_opened_at, merged_at, merged_by, first_review_at, pr_state, human_reviews, human_commits, steward_retries, merge_gate_decision, merge_gate_risk, merge_gate_reason, gate_agreed, gate_too_loose, gate_too_strict
FROM jobs
WHERE id IN (SELECT value FROM json_each(CAST(sqlc.arg(ids) AS TEXT))) AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
ORDER BY seq;

-- name: ListTouches :many
-- The job IDs are a JSON array.
SELECT job_id, kind, at FROM human_touches WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT)));

-- name: ListFeedbackRounds :many
-- The job IDs are a JSON array. A job with no round is left out.
SELECT job_id, CAST(COUNT(DISTINCT consumed_by_run) AS BIGINT) AS rounds
FROM job_entries
WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT))) AND kind IN ('comment', 'review') AND consumed_by_run IS NOT NULL
GROUP BY job_id;

-- name: ListEvalJobs :many
-- The factory snapshots are a JSON array of hashes.
SELECT * FROM jobs WHERE factory_snapshot IN (SELECT value FROM json_each(CAST(sqlc.arg(factory_snapshots) AS TEXT))) AND factory_snapshot <> '' ORDER BY created_at, id;

-- name: ListFinishedJobsOf :many
-- The pipelines are a JSON array of names. Eval jobs are left out.
SELECT id FROM jobs
WHERE agent IN (SELECT value FROM json_each(CAST(sqlc.arg(pipelines) AS TEXT))) AND state IN ('done', 'pr_ready', 'failed') AND source <> 'eval'
ORDER BY seq DESC LIMIT CAST(sqlc.arg(page) AS BIGINT) OFFSET CAST(sqlc.arg(skip) AS BIGINT);

-- name: ListJobMoves :many
-- The job IDs are a JSON array.
SELECT job_id, type, body FROM job_events WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT))) ORDER BY job_id, seq;

-- name: ListGateDecisions :many
-- The job IDs are a JSON array. A job waits from the end of a run until the decision, so the run
-- that ended last before a decision is the one that stopped at the gate. Each job gives its newest decisions.
SELECT decided.job_id, decided.type, CAST((
  SELECT ended.body FROM job_events ended
  WHERE ended.job_id = decided.job_id AND ended.seq < decided.seq AND ended.type = 'run.ended'
  ORDER BY ended.seq DESC LIMIT 1) AS TEXT) AS ended
FROM (
  SELECT job_id, seq, type, ROW_NUMBER() OVER (PARTITION BY job_id ORDER BY seq DESC) AS newest FROM job_events
  WHERE job_id IN (SELECT value FROM json_each(CAST(sqlc.arg(job_ids) AS TEXT)))
    AND type IN ('gate.approved', 'gate.denied', 'gate.sent_back', 'gate.timed_out')) decided
WHERE decided.newest <= CAST(sqlc.arg(page) AS BIGINT);

-- name: ListJobOrigins :many
SELECT DISTINCT origin FROM jobs WHERE origin <> '' AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT)))) ORDER BY origin;

-- name: ListJobsMovedSince :many
-- The repos are a JSON array, which counts unless every_repo is 1.
SELECT id, source, origin, repo, agent, state, created_at, updated_at, pr_opened_at, merged_at, merged_by, first_review_at, pr_state, human_reviews, human_commits, steward_retries, merge_gate_decision, merge_gate_risk, merge_gate_reason, gate_agreed, gate_too_loose, gate_too_strict
FROM jobs
WHERE (created_at >= CAST(sqlc.arg(since) AS TEXT) OR updated_at >= CAST(sqlc.arg(since) AS TEXT)
    OR pr_opened_at >= CAST(sqlc.arg(since) AS TEXT) OR merged_at >= CAST(sqlc.arg(since) AS TEXT))
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
ORDER BY seq;

-- name: ListMergedJobs :many
-- The repos are a JSON array, which counts unless every_repo is 1.
SELECT id, source, origin, repo, agent, state, created_at, updated_at, pr_opened_at, merged_at, merged_by, first_review_at, pr_state, human_reviews, human_commits, steward_retries, merge_gate_decision, merge_gate_risk, merge_gate_reason, gate_agreed, gate_too_loose, gate_too_strict
FROM jobs
WHERE merged_at >= CAST(sqlc.arg(since) AS TEXT)
  AND (CAST(sqlc.arg(every_repo) AS BIGINT) = 1 OR repo IN (SELECT value FROM json_each(CAST(sqlc.arg(repos) AS TEXT))))
ORDER BY seq;
