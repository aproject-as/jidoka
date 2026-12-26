package jobstore

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/runs"
)

// These tests name jobs that exist nowhere.

type fixture struct {
	t     *testing.T
	db    *database.DB
	store *Store
	now   time.Time
}

func open(t *testing.T) *fixture {
	t.Helper()
	db := databasetest.Open(t)
	f := &fixture{t: t, db: db, store: New(db), now: time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)}
	f.store.SetClock(func() time.Time { return f.now })
	return f
}

func (f *fixture) tx(work func(transaction) error) {
	f.t.Helper()
	if err := f.inTx(work); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) inTx(work func(transaction) error) error {
	return f.store.inTx(f.t.Context(), work)
}

func (f *fixture) enqueue(job, harness string) record.Run {
	f.t.Helper()
	var run record.Run
	f.tx(func(tx transaction) (err error) {
		run, err = enqueueRun(f.t.Context(), tx, newRun{JobID: job, Harness: harness}, f.now)
		return err
	})
	return run
}

func (f *fixture) claim(runID, runner string) {
	f.t.Helper()
	f.tx(func(tx transaction) error {
		return claimQueuedRun(f.t.Context(), tx, runID, runner, f.now.Add(10*time.Minute), f.now)
	})
}

func (f *fixture) finish(c record.Completion) error {
	f.t.Helper()
	return f.inTx(func(tx transaction) error {
		if _, err := lockRunning(f.t.Context(), tx, c.RunID); err != nil {
			return err
		}
		return finishRun(f.t.Context(), tx, c, f.now)
	})
}

func (f *fixture) running(job, runner string) string {
	f.t.Helper()
	run := f.enqueue(job, "claude")
	f.claim(run.ID, runner)
	return run.ID
}

func event(sequence int, kind, message string) json.RawMessage {
	body, _ := json.Marshal(runnerv1.RunEvent{Sequence: int64(sequence), Time: "2026-11-10T09:01:00Z", Type: kind, Message: message})
	return body
}

func output(sequence int, text string) json.RawMessage {
	body, _ := json.Marshal(runnerv1.RunEvent{Sequence: int64(sequence), Type: "process.output", Stream: "stdout", Encoding: "base64", Data: base64.StdEncoding.EncodeToString([]byte(text))})
	return body
}

func TestAClaimTakesAQueuedRunOnce(t *testing.T) {
	f := open(t)
	run := f.enqueue("job-1", "claude")
	if run.Status != runs.Queued || run.JobID != "job-1" || run.Kind != record.KindAgent || run.Harness != "claude" || run.Runner != "" || run.StartedAt != nil {
		t.Fatalf("queued run = %+v", run)
	}

	f.claim(run.ID, "runner-1")
	claimed, err := f.store.Run(t.Context(), run.ID)
	if err != nil || claimed.Status != runs.Running || claimed.Runner != "runner-1" || claimed.StartedAt == nil || !claimed.StartedAt.Equal(f.now) {
		t.Fatalf("claimed run = %+v, err = %v", claimed, err)
	}

	err = f.inTx(func(tx transaction) error {
		return claimQueuedRun(t.Context(), tx, run.ID, "runner-2", f.now, f.now)
	})
	if !errors.Is(err, errContended) {
		t.Fatalf("second claim = %v, want errContended", err)
	}
	if _, err := f.store.Run(t.Context(), "run_missing"); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("missing run = %v, want ErrNotFound", err)
	}
}

func TestQueuedPagesTheOldestRunsForTheHarnessesAndNoOthers(t *testing.T) {
	f := open(t)
	first := f.enqueue("job-1", "claude")
	f.enqueue("job-2", "codex")
	third := f.enqueue("job-3", "claude")
	f.enqueue("job-4", "pi")

	page, err := f.store.queuedRuns(t.Context(), []string{"claude", "pi"}, 2, 0)
	if err != nil || len(page) != 2 || page[0].ID != first.ID || page[1].ID != third.ID {
		t.Fatalf("first page = %+v, err = %v", page, err)
	}
	page, err = f.store.queuedRuns(t.Context(), []string{"claude", "pi"}, 2, 2)
	if err != nil || len(page) != 1 || page[0].JobID != "job-4" {
		t.Fatalf("second page = %+v, err = %v", page, err)
	}
}

func TestFinishRecordsTheResultAndWhatTheRunSaved(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	tokens, cost := int64(120), 0.5
	completion := record.Completion{
		RunID:      runID,
		Status:     runs.Failed,
		Report:     &runnerv1.Report{Outcome: "failed", Summary: "Broke"},
		Tokens:     &tokens,
		Cost:       &cost,
		Patch:      []byte("diff"),
		Reviews:    []runnerv1.Review{{Step: "review", Verdict: runnerv1.ReviewAccepted, Summary: "Fine \x00."}},
		FailedStep: "test",
		Checkpoint: &runnerv1.Checkpoint{FailedStep: "test", HeadSHA: "abc", BaseRef: "main", Patch: []byte("cp"), ControlFiles: map[string]string{"a": "b"}},
		Stages: []runnerv1.StageResult{
			{Name: "checkout", Kind: "run", State: "done", Outcome: "ok"},
			{Name: "test", Kind: "agent", State: "failed", Error: "boom", CostUnknown: true, DurationMillis: 40, Agents: []runnerv1.Agent{{ReportedOptions: runnerv1.ReportedOptions{Harness: "claude", Model: "opus"}}}},
		},
	}
	if err := f.finish(completion); err != nil {
		t.Fatal(err)
	}

	got, err := f.store.Run(t.Context(), runID)
	if err != nil || got.Status != runs.Failed || got.FailedStep != "test" || got.EndedAt == nil || !got.Patch || !got.Checkpoint ||
		got.Tokens == nil || *got.Tokens != 120 || got.Report == nil || got.Report.Summary != "Broke" {
		t.Fatalf("run = %+v, err = %v", got, err)
	}
	if patch, err := f.store.RunPatch(t.Context(), runID); err != nil || string(patch) != "diff" {
		t.Fatalf("patch = %q, err = %v", patch, err)
	}
	checkpoint, err := f.store.RunCheckpoint(t.Context(), runID)
	if err != nil || checkpoint.HeadSHA != "abc" || checkpoint.ControlFiles["a"] != "b" {
		t.Fatalf("checkpoint = %+v, err = %v", checkpoint, err)
	}
	reviews, err := f.store.RunReviews(t.Context(), "job-1")
	if err != nil || len(reviews) != 1 || len(reviews[0]) != 1 || reviews[0][0].Summary != "Fine \x00." {
		t.Fatalf("reviews = %+v, err = %v", reviews, err)
	}
	if reviews, err := f.store.RunReviews(t.Context(), "job-2"); err != nil || len(reviews) != 0 {
		t.Fatalf("another job's reviews = %+v, err = %v", reviews, err)
	}
	history, err := f.store.RunsOf(t.Context(), "job-1")
	if err != nil || len(history) != 1 || len(history[0].Stages) != 2 || history[0].Stages[0].Name != "checkout" || history[0].Stages[1].Name != "test" ||
		!history[0].Stages[1].CostUnknown || len(history[0].Stages[1].Agents) != 1 {
		t.Fatalf("history = %+v, err = %v", history, err)
	}

	if err := f.finish(completion); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("second finish = %v, want ErrNotActive", err)
	}
}

func TestAStepKeepsWhenItStartedAndWhatItsAgentsDid(t *testing.T) {
	f := open(t)
	runID := f.running("job-trace", "runner-1")
	started := time.Date(2026, 11, 10, 9, 1, 2, 123456789, time.UTC)
	tokens := int64(900)
	agent := runnerv1.Agent{
		Name: "coder", ReportedOptions: runnerv1.ReportedOptions{Harness: "claude", Model: "opus"}, StartedAt: started, EndedAt: started.Add(time.Minute),
		InputTokens: &tokens, Tools: []runnerv1.ToolCall{{Name: "Bash", StartedAt: started, Failed: true}}, ToolsDropped: 4,
	}
	if err := f.finish(record.Completion{RunID: runID, Status: runs.Succeeded, Stages: []runnerv1.StageResult{
		{Name: "checkout", Kind: "run", State: runnerv1.StageSkipped},
		{Name: "build", Kind: "agent", State: "succeeded", StartedAt: started, DurationMillis: 60_000, Agents: []runnerv1.Agent{agent}},
	}}); err != nil {
		t.Fatal(err)
	}

	stages, err := f.store.RunStages(t.Context(), runID)
	if err != nil || len(stages) != 2 {
		t.Fatalf("stages = %+v, err = %v", stages, err)
	}
	if !stages[0].StartedAt.IsZero() {
		t.Errorf("a step that never ran started at %v", stages[0].StartedAt)
	}
	if !stages[1].StartedAt.Equal(started) {
		t.Errorf("step started at %v, want %v", stages[1].StartedAt, started)
	}
	got := stages[1].Agents
	if len(got) != 1 || got[0].Name != "coder" || got[0].Model != "opus" || !got[0].EndedAt.Equal(agent.EndedAt) ||
		got[0].InputTokens == nil || *got[0].InputTokens != 900 || got[0].OutputTokens != nil ||
		len(got[0].Tools) != 1 || got[0].Tools[0].Name != "Bash" || !got[0].Tools[0].Failed || got[0].ToolsDropped != 4 {
		t.Errorf("agents = %+v, want what the runner reported", got)
	}
	history, err := f.store.RunsOf(t.Context(), "job-trace")
	if err != nil || len(history) != 1 || !history[0].Stages[1].StartedAt.Equal(started) {
		t.Errorf("RunsOf stages = %+v, err = %v", history, err)
	}
}

func TestARunThatSavedNothingHasNoPatchOrCheckpoint(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	if err := f.finish(record.Completion{RunID: runID, Status: runs.Succeeded}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.RunPatch(t.Context(), runID); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("patch = %v, want ErrNotFound", err)
	}
	if _, err := f.store.RunCheckpoint(t.Context(), runID); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("checkpoint = %v, want ErrNotFound", err)
	}
	if run, err := f.store.Run(t.Context(), runID); err != nil || run.Patch || run.Checkpoint {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
}

func TestARunThatIsNotRunningCannotBeLocked(t *testing.T) {
	f := open(t)
	queued := f.enqueue("job-1", "claude")
	lock := func(id string) error {
		return f.inTx(func(tx transaction) error {
			_, err := lockRunning(t.Context(), tx, id)
			return err
		})
	}
	if err := lock("run_missing"); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("missing run = %v, want ErrNotFound", err)
	}
	if err := lock(queued.ID); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("queued run = %v, want ErrNotActive", err)
	}
	f.claim(queued.ID, "runner-1")
	if err := lock(queued.ID); err != nil {
		t.Fatalf("running run = %v", err)
	}
}

func TestJobOfNamesTheJobOfARun(t *testing.T) {
	f := open(t)
	run := f.enqueue("job-7", "claude")
	f.tx(func(tx transaction) error {
		if job, err := jobOfRun(t.Context(), tx, run.ID); err != nil || job != "job-7" {
			t.Fatalf("job = %q, err = %v", job, err)
		}
		if _, err := jobOfRun(t.Context(), tx, "run_missing"); !errors.Is(err, record.ErrNotFound) {
			t.Fatalf("missing run = %v, want ErrNotFound", err)
		}
		return nil
	})
}

func TestIngestEventsIsOrderedAndIdempotent(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	ctx := t.Context()

	cursor, err := f.store.IngestEvents(ctx, runID, []json.RawMessage{event(1, "step.started", "name=checkout"), event(2, "process.output", "")})
	if err != nil || cursor != 2 {
		t.Fatalf("cursor = %d, err = %v", cursor, err)
	}
	if cursor, err = f.store.IngestEvents(ctx, runID, []json.RawMessage{event(2, "process.output", ""), event(3, "step.started", "name=test")}); err != nil || cursor != 3 {
		t.Fatalf("repeat and next: cursor = %d, err = %v", cursor, err)
	}
	if _, err = f.store.IngestEvents(ctx, runID, []json.RawMessage{event(5, "step.started", "name=late")}); err == nil {
		t.Fatal("an event after a gap was stored")
	}
	if _, err = f.store.IngestEvents(ctx, runID, []json.RawMessage{event(3, "step.started", "name=other")}); err == nil {
		t.Fatal("an event that contradicts a stored one was accepted")
	}
	if _, err = f.store.IngestEvents(ctx, runID, []json.RawMessage{json.RawMessage(`{"sequence":0}`)}); err == nil {
		t.Fatal("an invalid event was stored")
	}

	page, err := f.store.RunEvents(ctx, runID, 1)
	if err != nil || page.Cursor != 3 || len(page.Events) != 2 {
		t.Fatalf("page = %+v, err = %v", page, err)
	}
	if page, err = f.store.RunEvents(ctx, runID, 3); err != nil || page.Cursor != 3 || len(page.Events) != 0 {
		t.Fatalf("page after the last = %+v, err = %v", page, err)
	}

	if _, err = f.store.IngestEvents(ctx, "run_missing", []json.RawMessage{event(1, "step.started", "name=a")}); !errors.Is(err, record.ErrNotFound) {
		t.Fatalf("missing run = %v, want ErrNotFound", err)
	}
	if err = f.finish(record.Completion{RunID: runID, Status: runs.Succeeded}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.store.IngestEvents(ctx, runID, []json.RawMessage{event(4, "step.started", "name=a")}); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("finished run = %v, want ErrNotActive", err)
	}
}

func TestProgressFollowsTheStepAndTheActionItsAgentNamed(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	ctx := t.Context()
	if _, err := f.store.IngestEvents(ctx, runID, []json.RawMessage{
		event(1, "step.started", "name=work"),
		output(2, "Claude Code started\n▸ Read go.mod\nThinking\n▸ Run go te"),
	}); err != nil {
		t.Fatal(err)
	}
	progress, err := f.store.RunProgress(ctx, runID)
	if err != nil || progress.Step != "work" || progress.Action != "Read go.mod" || progress.StepStartedAt == nil {
		t.Fatalf("progress = %+v, err = %v", progress, err)
	}
	if _, err = f.store.IngestEvents(ctx, runID, []json.RawMessage{output(3, "st ./...\n")}); err != nil {
		t.Fatal(err)
	}
	if progress, err = f.store.RunProgress(ctx, runID); err != nil || progress.Action != "Run go test ./..." {
		t.Fatalf("progress = %+v, err = %v", progress, err)
	}
	if none, err := f.store.RunProgress(ctx, "run_missing"); err != nil || none != (record.Progress{}) {
		t.Fatalf("progress of a run that has none = %+v, err = %v", none, err)
	}
}

func TestEveryBatchOfOutputIsStoredWhateverItsBytes(t *testing.T) {
	const earlier = "▸ Read go.mod\n"
	for _, test := range []struct {
		name   string
		chunks []string // each is a batch of its own
		action string
	}{
		{"a character split across two batches", []string{"\xe2\x96", "\xb8 Read go.mod\n"}, "Read go.mod"},
		{"a NUL in the unfinished line", []string{earlier + "a\x00b", "c\n▸ Run ls\n"}, "Run ls"},
		{"an unfinished line that is not UTF-8", []string{earlier + "a\xffb", "c\n▸ Run ls\n"}, "Run ls"},
		{"an action with a NUL", []string{earlier, "▸ Run \x00ls\n"}, "Read go.mod"},
		{"an action that is not UTF-8", []string{earlier, "▸ Run \xffls\n"}, "Read go.mod"},
		{"an empty chunk", []string{"", earlier}, "Read go.mod"},
		{"an unfinished line too long to keep", []string{earlier + "▸ Run " + strings.Repeat("x", 4<<10), "y\n"}, "Read go.mod"},
		{"an action too long to show", []string{"▸ " + strings.Repeat("é", 201) + "\n"}, strings.Repeat("é", 199) + "…"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := open(t)
			runID := f.running("job-1", "runner-1")
			for i, chunk := range test.chunks {
				cursor, err := f.store.IngestEvents(t.Context(), runID, []json.RawMessage{output(i+1, chunk)})
				if err != nil || cursor != int64(i+1) {
					t.Fatalf("batch %d: cursor = %d, err = %v", i+1, cursor, err)
				}
			}
			if progress, err := f.store.RunProgress(t.Context(), runID); err != nil || progress.Action != test.action {
				t.Fatalf("action = %q, err = %v, want %q", progress.Action, err, test.action)
			}
		})
	}
}

func TestAStepNamedWithANULIsStoredWithoutIt(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	if cursor, err := f.store.IngestEvents(t.Context(), runID, []json.RawMessage{event(1, "step.started", "name=wo\x00rk")}); err != nil || cursor != 1 {
		t.Fatalf("cursor = %d, err = %v", cursor, err)
	}
	if progress, err := f.store.RunProgress(t.Context(), runID); err != nil || progress.Step != "work" {
		t.Fatalf("progress = %+v, err = %v", progress, err)
	}
}

func TestTheStepAtASequence(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	ctx := t.Context()
	if _, err := f.store.IngestEvents(ctx, runID, []json.RawMessage{
		event(1, "process.output", ""),
		event(2, "step.started", "name=checkout"),
		event(3, "process.output", ""),
		event(4, "step.started", "name=review"),
		event(5, "process.output", ""),
	}); err != nil {
		t.Fatal(err)
	}
	for at, want := range map[int64]string{0: "", 1: "", 2: "checkout", 3: "checkout", 4: "review", 5: "review"} {
		if got, err := f.store.StepAt(ctx, runID, at); err != nil || got != want {
			t.Fatalf("step at %d = %q, err = %v, want %q", at, got, err, want)
		}
	}
}

func TestLeasesRenewAndExpire(t *testing.T) {
	f := open(t)
	runID := f.running("job-1", "runner-1")
	f.tx(func(tx transaction) error {
		return renewRun(t.Context(), tx, runID, f.now.Add(30*time.Minute))
	})
	f.now = f.now.Add(20 * time.Minute)
	if expired, err := f.store.ExpiredRuns(t.Context()); err != nil || len(expired) != 0 {
		t.Fatalf("before the lease passes: expired = %v, err = %v", expired, err)
	}
	expire := func() error {
		return f.inTx(func(tx transaction) error {
			return expireRun(t.Context(), tx, runID, runs.Next(runs.Running, runs.LeaseLost{}), f.now)
		})
	}
	if err := expire(); !errors.Is(err, record.ErrNotActive) {
		t.Fatalf("expiring a run its runner renewed = %v, want %v", err, record.ErrNotActive)
	}
	f.now = f.now.Add(15 * time.Minute)
	if expired, err := f.store.ExpiredRuns(t.Context()); err != nil || len(expired) != 1 || expired[0].ID != runID || expired[0].JobID != "job-1" {
		t.Fatalf("after the lease passes: expired = %v, err = %v", expired, err)
	}
	if err := expire(); err != nil {
		t.Fatal(err)
	}
	if run, err := f.store.Run(t.Context(), runID); err != nil || run.Status != runs.Interrupted || run.EndedAt == nil {
		t.Fatalf("run = %+v, err = %v", run, err)
	}
	if expired, err := f.store.ExpiredRuns(t.Context()); err != nil || len(expired) != 0 {
		t.Fatalf("after the run ended: expired = %v, err = %v", expired, err)
	}
}

func TestStoppingAJobCancelsQueuedRunsAndAsksARunningOneToStop(t *testing.T) {
	f := open(t)
	running := f.running("job-1", "runner-1")
	other := f.enqueue("job-2", "claude")
	// A second active agent run for one job is refused, so the queued run
	// belongs to another job.
	f.tx(func(tx transaction) error { return stopRuns(t.Context(), tx, "job-1", f.now) })
	if run, _ := f.store.Run(t.Context(), running); run.Status != runs.Running || !run.CancelRequested {
		t.Fatalf("running run = %+v, want running and cancel requested", run)
	}
	if run, _ := f.store.Run(t.Context(), other.ID); run.Status != runs.Queued || run.CancelRequested {
		t.Fatalf("run of another job = %+v, want untouched", run)
	}

	f.tx(func(tx transaction) error { return stopRuns(t.Context(), tx, "job-2", f.now) })
	if run, _ := f.store.Run(t.Context(), other.ID); run.Status != runs.Cancelled || run.EndedAt == nil {
		t.Fatalf("queued run = %+v, want cancelled", run)
	}
}

func TestOnlyOneAgentRunOfAJobIsActive(t *testing.T) {
	f := open(t)
	f.enqueue("job-1", "claude")
	err := f.inTx(func(tx transaction) error {
		_, err := enqueueRun(t.Context(), tx, newRun{JobID: "job-1", Harness: "claude"}, f.now)
		return err
	})
	if !database.IsUniqueViolation(err) {
		t.Fatalf("second active run = %v, want a unique violation", err)
	}
}

func TestWhichJobsHaveActiveRuns(t *testing.T) {
	f := open(t)
	f.running("job-1", "runner-1")
	f.enqueue("job-2", "claude")
	ended := f.running("job-3", "runner-2")
	if err := f.finish(record.Completion{RunID: ended, Status: runs.Succeeded}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	f.tx(func(tx transaction) error {
		for job, want := range map[string]int{"job-1": 1, "job-2": 1, "job-3": 0, "job-4": 0} {
			if got, err := countActiveRuns(ctx, tx, job); err != nil || got != want {
				t.Fatalf("active runs of %s = %d, err = %v, want %d", job, got, err, want)
			}
		}
		running, err := runningJobIDs(ctx, tx)
		if err != nil || len(running) != 1 || !running["job-1"] {
			t.Fatalf("jobs with a running run = %v, err = %v", running, err)
		}
		return nil
	})
	if running, err := f.store.RunningJobIDs(ctx); err != nil || len(running) != 1 || !running["job-1"] {
		t.Fatalf("jobs with a running run = %v, err = %v", running, err)
	}
}

func TestLatestCheckpointIsTheLatestRunsAndOnlyAfterAFailure(t *testing.T) {
	f := open(t)
	ctx := t.Context()
	look := func() (resumable, bool) {
		t.Helper()
		found, ok, err := latestCheckpoint(ctx, f.store.pool, "job-1")
		if err != nil {
			t.Fatal(err)
		}
		var inTx resumable
		var okInTx bool
		f.tx(func(tx transaction) (err error) {
			inTx, okInTx, err = latestCheckpoint(ctx, tx, "job-1")
			return err
		})
		if okInTx != ok || inTx.RunID != found.RunID {
			t.Fatalf("in a transaction = (%+v, %v), outside = (%+v, %v)", inTx, okInTx, found, ok)
		}
		return found, ok
	}
	if _, ok := look(); ok {
		t.Fatal("a job without runs has a checkpoint")
	}
	failed := f.running("job-1", "runner-1")
	if err := f.finish(record.Completion{RunID: failed, Status: runs.Failed, Checkpoint: &runnerv1.Checkpoint{FailedStep: "test", HeadSHA: "abc"}}); err != nil {
		t.Fatal(err)
	}
	if found, ok := look(); !ok || found.RunID != failed || found.Checkpoint.FailedStep != "test" {
		t.Fatalf("latest = (%+v, %v)", found, ok)
	}
	later := f.running("job-1", "runner-1")
	if err := f.finish(record.Completion{RunID: later, Status: runs.Failed}); err != nil {
		t.Fatal(err)
	}
	if _, ok := look(); ok {
		t.Fatal("a failed run that saved none still reports the earlier checkpoint")
	}
	succeeded := f.running("job-1", "runner-1")
	if err := f.finish(record.Completion{RunID: succeeded, Status: runs.Succeeded, Checkpoint: &runnerv1.Checkpoint{FailedStep: "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, ok := look(); ok {
		t.Fatal("a succeeded run counts as resumable")
	}
}

func TestDropCheckpointsKeepsTheOneNamed(t *testing.T) {
	f := open(t)
	var ids []string
	for range 3 {
		id := f.running("job-1", "runner-1")
		if err := f.finish(record.Completion{RunID: id, Status: runs.Failed, Checkpoint: &runnerv1.Checkpoint{FailedStep: "test"}}); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	other := f.running("job-2", "runner-1")
	if err := f.finish(record.Completion{RunID: other, Status: runs.Failed, Checkpoint: &runnerv1.Checkpoint{FailedStep: "test"}}); err != nil {
		t.Fatal(err)
	}
	has := func(id string) bool {
		_, err := f.store.RunCheckpoint(t.Context(), id)
		return err == nil
	}
	f.tx(func(tx transaction) error { return dropCheckpoints(t.Context(), tx, "job-1", ids[2]) })
	if has(ids[0]) || has(ids[1]) || !has(ids[2]) || !has(other) {
		t.Fatalf("after keeping %s: %v %v %v, other job %v", ids[2], has(ids[0]), has(ids[1]), has(ids[2]), has(other))
	}
	f.tx(func(tx transaction) error { return dropCheckpoints(t.Context(), tx, "job-1", "") })
	if has(ids[2]) || !has(other) {
		t.Fatalf("after dropping all: the last is %v, the other job's is %v", has(ids[2]), has(other))
	}
}

func TestDeleteForJobRemovesItsRunsAndWhatTheySaved(t *testing.T) {
	f := open(t)
	doomed := f.running("job-1", "runner-1")
	if _, err := f.store.IngestEvents(t.Context(), doomed, []json.RawMessage{event(1, "step.started", "name=a")}); err != nil {
		t.Fatal(err)
	}
	if err := f.finish(record.Completion{RunID: doomed, Status: runs.Failed, Patch: []byte("p"), Checkpoint: &runnerv1.Checkpoint{FailedStep: "a"}, Stages: []runnerv1.StageResult{{Name: "a", Kind: "run", State: "failed"}}}); err != nil {
		t.Fatal(err)
	}
	kept := f.running("job-2", "runner-1")
	if err := f.finish(record.Completion{RunID: kept, Status: runs.Succeeded, Patch: []byte("p")}); err != nil {
		t.Fatal(err)
	}

	f.tx(func(tx transaction) error { return deleteRuns(t.Context(), tx, "job-1") })
	for table, column := range map[string]string{"runs": "id", "run_activity_events": "run", "run_progress": "run", "run_stages": "run", "run_patches": "run", "run_checkpoints": "run"} {
		var n int
		if err := databasetest.SQL(f.db).QueryRowContext(t.Context(), `SELECT COUNT(*) FROM `+table+` WHERE `+column+`=?`, doomed).Scan(&n); err != nil || n != 0 {
			t.Fatalf("%s still has %d rows of the deleted job, err = %v", table, n, err)
		}
	}
	if history, err := f.store.RunsOf(t.Context(), "job-2"); err != nil || len(history) != 1 {
		t.Fatalf("another job's runs = %+v, err = %v", history, err)
	}
}

func TestPruningKeepsProtectedJobsRunningJobsAndNamedCheckpoints(t *testing.T) {
	f := open(t)
	ctx := t.Context()
	long := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)

	ended := func(job string) string {
		t.Helper()
		f.now = long
		id := f.running(job, "runner-1")
		if _, err := f.store.IngestEvents(ctx, id, []json.RawMessage{event(1, "step.started", "name=a")}); err != nil {
			t.Fatal(err)
		}
		if err := f.finish(record.Completion{RunID: id, Status: runs.Failed, Patch: []byte("p"), Checkpoint: &runnerv1.Checkpoint{FailedStep: "a"}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	free := ended("free")
	protected := ended("protected")
	resuming := ended("resuming")
	busy := ended("busy")
	f.running("busy", "runner-1")
	f.now = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	recent := f.running("recent", "runner-1")
	if _, err := f.store.IngestEvents(ctx, recent, []json.RawMessage{event(1, "step.started", "name=a")}); err != nil {
		t.Fatal(err)
	}
	if err := f.finish(record.Completion{RunID: recent, Status: runs.Failed, Patch: []byte("p"), Checkpoint: &runnerv1.Checkpoint{FailedStep: "a"}}); err != nil {
		t.Fatal(err)
	}

	age := 30 * 24 * time.Hour
	var pruned prunedBlobs
	var checkpoints int64
	f.tx(func(tx transaction) (err error) {
		before := f.now.Add(-age)
		kept := []string{"protected"}
		found, err := jobsToPrune(ctx, tx, before, kept, "", 10)
		if err != nil {
			return err
		}
		if !slices.Equal(found, []string{"free", "resuming"}) {
			t.Errorf("jobsToPrune = %v, want the free jobs with an old run and no active one", found)
		}
		if next, err := jobsToPrune(ctx, tx, before, kept, "free", 1); err != nil || !slices.Equal(next, []string{"resuming"}) {
			t.Errorf("jobsToPrune after free = (%v, %v), want resuming", next, err)
		}
		if pruned, err = pruneBlobs(ctx, tx, before, []string{"free", "resuming", "busy", "recent"}); err != nil {
			return err
		}
		if left, err := jobsToPrune(ctx, tx, before, kept, "", 10); err != nil || len(left) != 0 {
			t.Errorf("jobsToPrune after the prune = (%v, %v), want none", left, err)
		}
		expired, err := expiredCheckpoints(ctx, tx, before, kept, "", 10)
		if err != nil {
			return err
		}
		var free []string
		for _, c := range expired {
			if c.RunID != resuming {
				free = append(free, c.RunID)
			}
		}
		checkpoints, err = deleteCheckpoints(ctx, tx, free)
		return err
	})
	if pruned != (prunedBlobs{ActivityEvents: 2, Patches: 2, Progress: 2}) || checkpoints != 1 {
		t.Fatalf("pruned = %+v and %d checkpoints", pruned, checkpoints)
	}
	count := func(table, id string) int {
		t.Helper()
		var n int
		if err := databasetest.SQL(f.db).QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE run=?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, check := range []struct {
		name, id string
		blobs    int
		cp       int
	}{
		{"free", free, 0, 0},
		{"protected", protected, 1, 1},
		{"resuming", resuming, 0, 1},
		{"busy", busy, 1, 1},
		{"recent", recent, 1, 1},
	} {
		if got := count("run_patches", check.id); got != check.blobs {
			t.Errorf("%s: patches = %d, want %d", check.name, got, check.blobs)
		}
		if got := count("run_activity_events", check.id); got != check.blobs {
			t.Errorf("%s: events = %d, want %d", check.name, got, check.blobs)
		}
		if got := count("run_checkpoints", check.id); got != check.cp {
			t.Errorf("%s: checkpoints = %d, want %d", check.name, got, check.cp)
		}
	}
	if history, err := f.store.RunsOf(ctx, "free"); err != nil || len(history) != 1 {
		t.Fatalf("the run of a pruned job stays: %+v, err = %v", history, err)
	}
}

func TestTheQueueAndTheRunsARunnerHolds(t *testing.T) {
	f := open(t)
	ctx := t.Context()
	f.running("job-1", "runner-1")
	f.now = f.now.Add(time.Minute)
	f.enqueue("job-2", "claude")
	later := f.now
	f.now = f.now.Add(time.Minute)
	f.enqueue("job-3", "codex")
	f.now = later.Add(-time.Minute)

	queue, err := f.store.QueueStats(ctx)
	if err != nil || queue.Waiting != 2 || queue.Oldest == nil || !queue.Oldest.Equal(later) {
		t.Fatalf("queue = %+v, err = %v", queue, err)
	}
	running, err := f.store.RunningRuns(ctx)
	if err != nil || len(running) != 1 || running[0].Runner != "runner-1" || running[0].JobID != "job-1" || running[0].Kind != record.KindAgent || running[0].StartedAt.IsZero() {
		t.Fatalf("running = %+v, err = %v", running, err)
	}
	f.tx(func(tx transaction) error {
		for runner, want := range map[string]int{"runner-1": 1, "runner-2": 0} {
			if got, err := f.store.RunningOn(ctx, tx.Tx, runner); err != nil || got != want {
				t.Fatalf("runs held by %s = %d, err = %v, want %d", runner, got, err, want)
			}
		}
		return nil
	})
}

func TestTheSnapshotsInUseAreThoseOfQueuedAndRunningRuns(t *testing.T) {
	f := open(t)
	queue := func(job, hash string) string {
		t.Helper()
		var id string
		f.tx(func(tx transaction) error {
			run, err := enqueueRun(t.Context(), tx, newRun{JobID: job, Harness: "claude", FactorySnapshot: hash}, f.now)
			id = run.ID
			return err
		})
		return id
	}
	queue("job-1", "hash-queued")
	running := queue("job-2", "hash-running")
	f.claim(running, "runner-1")
	finished := queue("job-3", "hash-finished")
	f.claim(finished, "runner-1")
	if err := f.finish(record.Completion{RunID: finished, Status: runs.Succeeded}); err != nil {
		t.Fatal(err)
	}
	queue("job-4", "")

	f.tx(func(tx transaction) error {
		hashes, err := activeSnapshots(t.Context(), tx)
		if err != nil || len(hashes) != 2 {
			t.Fatalf("hashes = %v, err = %v", hashes, err)
		}
		got := map[string]bool{hashes[0]: true, hashes[1]: true}
		if !got["hash-queued"] || !got["hash-running"] {
			t.Fatalf("hashes = %v", hashes)
		}
		return nil
	})
}

func TestEventStepNameReadsStepEvents(t *testing.T) {
	for _, test := range []struct {
		event runnerv1.RunEvent
		name  string
		ok    bool
	}{
		{runnerv1.RunEvent{Type: "step.started", Message: "name=checkout"}, "checkout", true},
		{runnerv1.RunEvent{Type: "step.started"}, "step", true},
		{runnerv1.RunEvent{Type: "process.output"}, "", false},
	} {
		if name, ok := EventStepName(test.event); name != test.name || ok != test.ok {
			t.Errorf("EventStepName(%+v) = (%q, %v), want (%q, %v)", test.event, name, ok, test.name, test.ok)
		}
	}
}

func TestFirstHomeIsTheOldestRunsThatHadOne(t *testing.T) {
	f := open(t)
	if home, err := f.store.FirstHome(t.Context(), "job-1"); err != nil || home != (record.Home{}) {
		t.Fatalf("home = %+v, err = %v; want none", home, err)
	}
	for _, commit := range []string{"", "first", "second"} {
		id := f.running("job-1", "runner-1")
		if commit != "" {
			if err := f.store.SetRunHome(t.Context(), id, record.Home{Repo: "owner/home", SHA: commit}); err != nil {
				t.Fatal(err)
			}
		}
		if run, err := f.store.Run(t.Context(), id); err != nil || run.Home.SHA != commit {
			t.Fatalf("run = %+v, err = %v", run, err)
		}
		if err := f.finish(record.Completion{RunID: id, Status: runs.Failed}); err != nil {
			t.Fatal(err)
		}
		f.now = f.now.Add(time.Minute)
	}
	if home, err := f.store.FirstHome(t.Context(), "job-1"); err != nil || home != (record.Home{Repo: "owner/home", SHA: "first"}) {
		t.Fatalf("home = %+v, err = %v; want the first", home, err)
	}
}
