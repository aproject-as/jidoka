package engine_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/engine/enginetest"
	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/factory/live"
	"github.com/LeonBerner/tsune/internal/factory/live/livetest"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

const candidatePipeline = `description: The candidate.
merge_gate_run: merge
steps:
  - name: checkout
    run: git-clone
  - name: implement
    run: candidate.sh
  - name: merge
    run: tsune merge
`

var evalBase = strings.Repeat("d", 40)

func newEvalJob(t *testing.T, e *engine.Engine, snapshot record.Snapshot) record.Job {
	t.Helper()
	job := newJob(t, e, record.NewJob{
		Source:    record.OriginEval,
		SourceKey: "eval:" + snapshot.Hash() + ":" + t.Name(),
		Snapshot:  snapshot,
		BaseSHA:   evalBase,
		ReplayOf:  "j_replayed",
		Trial:     1,
	})
	return job
}

func TestAnEvalJobRunsWithItsCandidateFromItsBaseCommit(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "current rules")))
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)

	other := restartedOn(t, e, loadSources(t, sourcesWith(quickPipeline, "newer rules")), time.Hour, "bot-one")
	setAutoMerge(other, "owner/repo", true)
	request := assignRun(t, other)
	if len(request.Steps) != 2 || request.Steps[1].Run != "candidate.sh" || request.Files["prompts/rules.md"] != "candidate rules" {
		t.Fatalf("the eval run did not get its candidate: steps = %+v, files = %v", request.Steps, request.Files)
	}
	if request.Issue != "" {
		t.Fatalf("the eval run names issue %q, want none, so its pull request stays off the real issue", request.Issue)
	}
	if request.BaseSHA != evalBase || request.Vars["auto_merge"] != "false" {
		t.Fatalf("base = %q, auto_merge = %q, want the job's base commit and auto-merge off", request.BaseSHA, request.Vars["auto_merge"])
	}
	if got := jobOf(t, other, job.ID).FactorySnapshot; got != candidate.Hash {
		t.Fatalf("job keeps %q, want %q", got, candidate.Hash)
	}
}

func evalJobWithPR(t *testing.T, e *engine.Engine) (record.Job, *forgetest.Pull) {
	t.Helper()
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42})
	pull := &forgetest.Pull{
		PR:     forge.PullRequest{Number: 42, URL: "https://github.com/owner/repo/pull/42", State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"},
		Checks: []forge.Check{{Name: "test", State: forge.CheckPass}},
	}
	fakeForge(e).SetPull("owner/repo", pull)
	run := assignRun(t, e)
	completion := succeed(runnerv1.OutcomeNoChange, "Opened https://github.com/owner/repo/pull/42")
	completion.Ship = &runnerv1.Ship{Verdict: runnerv1.ReviewAccepted, WithoutReview: true, Head: "sha1", MergeGateDecision: "approve", MergeGateRisk: "low"}
	handOver(t, e, run, completion)
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.Shipping != "" {
		t.Fatalf("eval job = %+v, want its pull request ready and unwatched", got)
	}
	return job, pull
}

func TestAnEvalJobsPullRequestIsClosedWithItsBranchAndNeverMerged(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	e.PublicURL = "https://tsune.example.test/"
	job, pull := evalJobWithPR(t, e)
	checkPRs(t, e)

	got := jobOf(t, e, job.ID)
	if got.State != jobs.Done || got.PRState != jobs.PRClosed || len(pull.Merged) != 0 || pull.PR.State != forge.PRClosed {
		t.Fatalf("eval job = %+v, pull request %s, merged %v; want it done with its pull request closed, never merged", got, pull.PR.State, pull.Merged)
	}
	if deleted := fakeForge(e).DeletedBranches("owner/repo"); !slices.Equal(deleted, []string{job.Branch()}) {
		t.Fatalf("deleted branches %q, want %q", deleted, job.Branch())
	}
	note := "Eval job `" + job.ID + "` replayed `j_replayed` for eval `" + job.FactorySnapshot +
		"`. Tsune closes eval pull requests; the change is on [the job page](https://tsune.example.test/#/jobs/" + job.ID + ")."
	if comments := fakeForge(e).Comments(); !slices.Equal(comments, []forgetest.Comment{{Repo: "owner/repo", Number: 42, Body: forge.Mark(note)}}) {
		t.Fatalf("comments = %+v, want one that says why it closed", comments)
	}
	if live, err := e.Store.LiveJobs(t.Context()); err != nil || slices.Contains(live, job.ID) {
		t.Fatalf("live jobs = %v, %v; want no workflow left watching the eval job", live, err)
	}
}

func TestAnEvalJobsBranchIsDeletedWhenAPersonClosedItsPullRequest(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	job, _ := evalJobWithPR(t, e)
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42, Closed: true})
	checkPRs(t, e)

	if got := jobOf(t, e, job.ID); got.State != jobs.Done || got.PRState != jobs.PRClosed {
		t.Fatalf("eval job = %+v, want it done with its pull request closed", got)
	}
	if deleted := fakeForge(e).DeletedBranches("owner/repo"); !slices.Equal(deleted, []string{job.Branch()}) {
		t.Fatalf("deleted branches %q, want %q", deleted, job.Branch())
	}
	if comments := fakeForge(e).Comments(); len(comments) != 0 {
		t.Fatalf("comments = %+v, want none on a pull request a person closed", comments)
	}
}

func TestTheLogSaysOnceThatAnEvalJobHasNoPullRequestToClose(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	job, _ := evalJobWithPR(t, e)
	log := &strings.Builder{}
	e.Log = log
	lost := "job " + job.ID + " (owner/repo): cannot close the pull request of this eval job"
	lines := func() int { return strings.Count(log.String(), lost) }

	fakeForge(e).SetPR("owner/repo", job.Branch(), nil)
	checkPRs(t, e)
	checkPRs(t, e)
	if lines() != 1 {
		t.Fatalf("log = %q, want one line for the eval job", log)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady {
		t.Fatalf("the eval job is %s, want it to wait for its pull request", got.State)
	}
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42})
	checkPRs(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Done || lines() != 1 {
		t.Fatalf("the eval job is %s and log = %q, want it done after Tsune found its pull request", got.State, log)
	}
}

func TestTheLogIsQuietAboutAPersonsJobWithNoPullRequest(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, record.NewJob{})
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42})
	prReady(t, e, job)
	fakeForge(e).SetPR("owner/repo", job.Branch(), nil)
	log := &strings.Builder{}
	e.Log = log
	checkPRs(t, e)
	if log.Len() != 0 {
		t.Fatalf("log = %q, want nothing", log)
	}
}

func TestOnlyAnEvalJobsPullRequestIsClosed(t *testing.T) {
	e := newEngine(t)
	job := newJob(t, e, record.NewJob{})
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42})
	prReady(t, e, job)
	checkPRs(t, e)
	checkPRs(t, e)

	if got := jobOf(t, e, job.ID); got.State != jobs.PRReady || got.PRState != jobs.PROpen {
		t.Fatalf("job = %+v, want its pull request left open", got)
	}
	if deleted, comments := fakeForge(e).DeletedBranches("owner/repo"), fakeForge(e).Comments(); len(deleted) != 0 || len(comments) != 0 {
		t.Fatalf("deleted branches %q and comments %+v, want none", deleted, comments)
	}
}

func TestOnlyAnEvalJobsMergeGateRunGetsThePullRequestItReplays(t *testing.T) {
	for _, test := range []struct {
		name   string
		merged bool
		want   int
	}{
		{name: "merged", merged: true, want: 7},
		{name: "closed", want: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
			original := newJob(t, e, record.NewJob{})
			fakeForge(e).SetPR("owner/repo", original.Branch(), &forge.PR{Number: 7, Merged: test.merged, Closed: !test.merged})
			complete(t, e, assignRun(t, e).RunID, succeed(runnerv1.OutcomeNoChange, "Done."))
			if got := jobOf(t, e, original.ID); got.State != jobs.Done || got.PRNumber != 7 {
				t.Fatalf("original = %+v, want done with pull request 7", got)
			}
			candidate, err := e.Candidate(sourcesWith(candidatePipeline, "rules"))
			if err != nil {
				t.Fatal(err)
			}
			replay := newJob(t, e, record.NewJob{
				Source:    record.OriginEval,
				SourceKey: "eval:replay",
				Snapshot:  candidate.Snapshot,
				BaseSHA:   evalBase,
				ReplayOf:  original.ID,
				Trial:     1,
			})
			fakeForge(e).SetPR("owner/repo", replay.Branch(), &forge.PR{Number: 42})
			fakeForge(e).SetPull("owner/repo", &forgetest.Pull{PR: forge.PullRequest{Number: 42, State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})

			implement := assignRun(t, e)
			if implement.ReplayPR != 0 {
				t.Fatalf("the eval job's first run gets pull request %d, want none", implement.ReplayPR)
			}
			opened(t, e, implement)
			gate := assignRun(t, e)
			if gate.HeadSHA != "sha1" || gate.ReplayPR != test.want {
				t.Fatalf("the merge gate run at %q gets pull request %d, want %d", gate.HeadSHA, gate.ReplayPR, test.want)
			}
		})
	}
}

func TestOnlyAnEvalJobsMergeGateRunKeepsItsHeldOutTests(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(candidatePipeline, "rules")))
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)
	fakeForge(e).SetPR("owner/repo", job.Branch(), &forge.PR{Number: 42})
	fakeForge(e).SetPull("owner/repo", &forgetest.Pull{PR: forge.PullRequest{Number: 42, State: forge.PROpen, MergeState: forge.MergeReady, HeadSHA: "sha1"}})
	held := &runnerv1.Holdout{PullRequest: 7, Files: []string{"calc_test.go"}, Command: []string{"go", "test"}, ExitCode: 1, Output: "--- FAIL"}

	implement := assignRun(t, e)
	forged := succeed(runnerv1.OutcomeNoChange, "Opened a pull request.")
	forged.Holdout = &runnerv1.Holdout{PullRequest: 7, Files: []string{"calc_test.go"}, Command: []string{"true"}, Passed: true}
	complete(t, e, implement.RunID, forged)
	gate := assignRun(t, e)
	invalid := succeed(runnerv1.OutcomeNoChange, "Judged.")
	invalid.Holdout = &runnerv1.Holdout{PullRequest: 7, Files: []string{"calc_test.go"}, Command: []string{"go", "test"}, ExitCode: 1, Passed: true}
	if err := e.Complete(t.Context(), gate.RunID, invalid); !errors.Is(err, engine.ErrInvalidCompletion) {
		t.Fatalf("a holdout that passed with exit code 1: err = %v, want ErrInvalidCompletion", err)
	}
	judged := succeed(runnerv1.OutcomeNoChange, "Judged.")
	judged.Holdout = held
	complete(t, e, gate.RunID, judged)

	ran, err := storeOf(e).RanByJob(t.Context(), []string{job.ID}, time.Now())
	if err != nil || len(ran[job.ID]) != 2 {
		t.Fatalf("runs = %+v, err = %v", ran, err)
	}
	if got := ran[job.ID][0].Holdout; got != nil {
		t.Fatalf("the implement run keeps the holdout its step left: %+v", got)
	}
	if got := ran[job.ID][1].Holdout; !reflect.DeepEqual(got, held) {
		t.Fatalf("the merge gate run keeps %+v, want %+v", got, held)
	}
}

type lostSnapshot struct{}

func (lostSnapshot) Hash() string                        { return "lost" }
func (lostSnapshot) Keep(context.Context, *sql.Tx) error { return nil }

func TestAnEvalJobWhoseCandidateIsGoneCannotRun(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	job := newEvalJob(t, e, lostSnapshot{})
	queueRuns(t, e)
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s, want failed", got.State)
	}
	if message := lastMessage(t, e, job.ID); !strings.Contains(message, "cannot run its candidate factory: its factory snapshot is unavailable") {
		t.Fatalf("message = %q", message)
	}
}

func TestAnEvalRunWithoutItsCandidateIsRefusedNotRunWithTheCurrentFactory(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	job := newEvalJob(t, e, lostSnapshot{})
	if _, err := e.Store.QueueRun(t.Context(), job.ID, runnerv1.StepsHarness, lostSnapshot{}, 0); err != nil {
		t.Fatal(err)
	}
	request, err := e.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v, want the run refused", request, err)
	}
	if got := jobOf(t, e, job.ID); got.State != jobs.Failed {
		t.Fatalf("state = %s, want failed", got.State)
	}
}

func TestAnEvalRunWaitsWhileItsCandidateCannotBeReadForAMoment(t *testing.T) {
	db := databasetest.OpenSQLite(t)
	store := jobstore.New(db)
	e := enginetest.New(t, engine.Options{Store: store, Snapshots: factory.NewStore(db, store), Live: livetest.New(live.Settings{Factory: loadSources(t, sourcesWith(quickPipeline, "rules")), RunTimeout: time.Hour, Handle: "bot-one"})})
	candidate, err := e.Candidate(sourcesWith(candidatePipeline, "candidate rules"))
	if err != nil {
		t.Fatal(err)
	}
	job := newEvalJob(t, e, candidate.Snapshot)
	queueRuns(t, e)

	other := restartedOn(t, e, loadSources(t, sourcesWith(quickPipeline, "newer rules")), time.Hour, "bot-one")
	rename := func(from, to string) {
		if _, err := db.Pool().ExecContext(t.Context(), "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
			t.Fatal(err)
		}
	}
	rename("factory_snapshots", "factory_snapshots_away")
	request, err := other.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request != nil {
		t.Fatalf("request = %+v, err = %v, want the run left queued", request, err)
	}
	if got := jobOf(t, other, job.ID); got.State != jobs.Working {
		t.Fatalf("state = %s, want working", got.State)
	}

	rename("factory_snapshots_away", "factory_snapshots")
	request, err = other.Assign(t.Context(), "runner-1", runnerv1.Hello{Harnesses: []string{"steps"}})
	if err != nil || request == nil || request.Steps[1].Run != "candidate.sh" {
		t.Fatalf("request = %+v, err = %v, want the run with its candidate", request, err)
	}
}

func TestACandidateMustBeAValidFactory(t *testing.T) {
	e := newSnapshotEngine(t, loadSources(t, sourcesWith(quickPipeline, "rules")))
	if _, err := e.Candidate(map[string]string{"pipelines/default.yaml": "steps: [}"}); err == nil {
		t.Fatal("an unreadable candidate was accepted")
	}
	if _, err := e.Candidate(nil); err == nil {
		t.Fatal("an empty candidate was accepted")
	}
}
