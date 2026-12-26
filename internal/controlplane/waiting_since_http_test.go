package controlplane_test

import (
	"fmt"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/controlplane/planetest"
	"github.com/LeonBerner/tsune/internal/runs"
)

func waitsSince(job *tsunev1.Job) *timestamppb.Timestamp {
	switch groupFor(job) {
	case needsPerson:
		if job.State == tsunev1.JobState_JOB_STATE_WAITING {
			return job.Gate.GetWaitingSince()
		}
		return job.PullRequest.GetStateChangedAt()
	case groupFailed:
		return job.UpdatedAt
	}
	return nil
}

func sameTime(one, other *timestamppb.Timestamp) bool {
	return (one == nil) == (other == nil) && one.AsTime().Equal(other.AsTime())
}

func TestEachJobInAnAnswerSaysSinceWhenItWaits(t *testing.T) {
	eachAnswerWithAJob(t, func(t *testing.T, _ *place, jobs []*tsunev1.Job) {
		for _, job := range jobs {
			if want := waitsSince(job); !sameTime(job.WaitingSince, want) {
				t.Errorf("job %s, which is %s, waits since %v, want %v", job.Id, job.State, job.WaitingSince, want)
			}
		}
	})
}

func TestAJobWaitsSinceOneTimeOnItsPageAndInEachList(t *testing.T) {
	at := newGroupedJobs(t)
	pages := map[string]*timestamppb.Timestamp{}
	for id, group := range at.groups {
		job := at.Job(t, id).Job
		pages[id] = job.WaitingSince
		if want := waitsSince(job); !sameTime(job.WaitingSince, want) {
			t.Errorf("the page of a job that is %s says %v, want %v", job.State, job.WaitingSince, want)
		}
		if waits := group == needsPerson || group == groupFailed; (job.WaitingSince != nil) != waits {
			t.Errorf("the page of a job that is %s, in %s, says %v, want a time = %v", job.State, group, job.WaitingSince, waits)
		}
	}
	for where, request := range map[string]*tsunev1.ListJobsRequest{"list": {}, "board": board(), "inbox": {View: tsunev1.JobListView_JOB_LIST_VIEW_INBOX}} {
		for _, job := range listed(t, at.Plane, request).Jobs {
			if !sameTime(job.WaitingSince, pages[job.Id]) {
				t.Errorf("the %s says that a job that is %s waits since %v, and its page says %v", where, job.State, job.WaitingSince, pages[job.Id])
			}
		}
	}
}

func TestAJobThatTheStreamNamesHasItsNewTime(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	p := planetest.Start(t, planetest.Options{Clock: clock, Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	id := p.StartJob(t, planetest.NewJob("streamed")).Id
	run := runner.Next(t).RunID
	stream := watchBoard(t, p)
	named := func(when string, state tsunev1.JobState) *timestamppb.Timestamp {
		t.Helper()
		for {
			untilNamed(stream, id)
			job := p.Job(t, id).Job
			if job.State != state {
				continue
			}
			list := listed(t, p, &tsunev1.ListJobsRequest{})
			if len(list.Jobs) != 1 || !sameTime(list.Jobs[0].WaitingSince, job.WaitingSince) {
				t.Errorf("%s: the list says %v, and the page says %v", when, list.Jobs, job.WaitingSince)
			}
			if want := waitsSince(job); !sameTime(job.WaitingSince, want) {
				t.Errorf("%s: the job waits since %v, want %v", when, job.WaitingSince, want)
			}
			return job.WaitingSince
		}
	}
	runner.Complete(t, run, pausedAtTheSpec("Go?"))
	atGate := named("at the gate", tsunev1.JobState_JOB_STATE_WAITING)
	clock.Advance(time.Minute)
	planetest.Must(t, p.Operator.Jobs.ApproveGate, &tsunev1.ApproveGateRequest{JobId: id})
	named("after the approval", tsunev1.JobState_JOB_STATE_QUEUED)
	clock.Advance(time.Minute)
	runner.Complete(t, runner.Next(t).RunID, runnerv1.Completion{State: string(runs.Failed), FailedStep: "implement", Error: "it broke"})
	if failed := named("after the failure", tsunev1.JobState_JOB_STATE_FAILED); !failed.AsTime().After(atGate.AsTime()) {
		t.Errorf("the job failed at %v and stopped at its gate at %v, want the failure later", failed, atGate)
	}
}

func TestTheInboxIsInTheOrderOfWaitingSince(t *testing.T) {
	clock := planetest.NewClock(time.Now())
	p := planetest.Start(t, planetest.Options{Clock: clock, Factory: planetest.Pipelines(gated())})
	runner := p.NewRunner(t, "runner-1")
	var want []string
	for i, end := range []struct {
		completion runnerv1.Completion
		state      tsunev1.JobState
	}{
		{broken, tsunev1.JobState_JOB_STATE_FAILED},
		{pausedAtTheSpec("One?"), tsunev1.JobState_JOB_STATE_WAITING},
		{broken, tsunev1.JobState_JOB_STATE_FAILED},
		{pausedAtTheSpec("Two?"), tsunev1.JobState_JOB_STATE_WAITING},
	} {
		id := p.StartJob(t, planetest.NewJob(fmt.Sprint("job ", i))).Id
		runner.Complete(t, runner.Next(t).RunID, end.completion)
		p.WaitForState(t, id, end.state)
		clock.Advance(time.Minute)
		want = append(want, id)
	}
	want = []string{want[1], want[3], want[2], want[0]}
	list, ids := inboxOf(t, p.Operator, &tsunev1.ListJobsRequest{})
	for i := range want {
		if len(ids) != len(want) || ids[i] != want[i] {
			t.Fatalf("the inbox has %v, want the gates with the oldest first and then the failures with the newest first, %v", ids, want)
		}
	}
	times := make([]time.Time, len(list.Jobs))
	for i, job := range list.Jobs {
		if job.WaitingSince == nil {
			t.Fatalf("the inbox has a job that is %s with no time", job.State)
		}
		times[i] = job.WaitingSince.AsTime()
	}
	if !times[0].Before(times[1]) || !times[2].After(times[3]) {
		t.Errorf("the inbox has the times %v, want the first two up and the last two down", times)
	}
}
