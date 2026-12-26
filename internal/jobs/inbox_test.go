package jobs

import (
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

func TestTheInboxHasWhatNeedsAPersonAndWhatFailedInTheLastSevenDays(t *testing.T) {
	const week = 7 * 24 * time.Hour
	for _, state := range States {
		for _, waits := range []bool{false, true} {
			for _, age := range []time.Duration{0, week, week + time.Second, 52 * week} {
				want := Job{State: state}.Group(waits) == GroupNeedsPerson || state == Failed && age <= week
				job := Job{State: state, UpdatedAt: now.Add(-age)}
				if got := job.InInbox(waits, now); got != want {
					t.Errorf("a job that is %s, waits for checks = %v, and changed %s ago: in the inbox = %v, want %v", state, waits, age, got, want)
				}
			}
		}
	}
}

func TestAFailureThatAPersonCanRepairLeavesTheInboxLikeEachOther(t *testing.T) {
	for name, job := range map[string]Job{
		"a held push":         {PushHeld: &PushHeld{Step: "publish"}},
		"a job over budget":   {OverBudget: &runnerv1.OverBudget{}},
		"any other failure":   {},
		"an automation's job": {Automation: true},
	} {
		job.State = Failed
		job.UpdatedAt = now.Add(-FailedInInbox)
		if !job.InInbox(false, now) {
			t.Errorf("%s is not in the inbox after exactly 7 days", name)
		}
		if job.InInbox(false, now.Add(time.Second)) {
			t.Errorf("%s is in the inbox after 7 days and a second", name)
		}
	}
}

func TestTheInboxStartsWithTheLongestWaitAndEndsWithTheOldestFailure(t *testing.T) {
	ago := func(hours int) *time.Time { return at(now.Add(-time.Duration(hours) * time.Hour)) }
	changed := *ago(0)
	order := []struct {
		name string
		job  Job
	}{
		{"a gate that waits for 9 days", Job{State: Waiting, UpdatedAt: changed, Gate: &Gate{WaitingSince: ago(9 * 24)}}},
		{"a pull request that is open for 8 days", Job{State: PRReady, UpdatedAt: changed, PRStateAt: ago(8 * 24)}},
		{"a gate that waits for 5 hours", Job{State: Waiting, UpdatedAt: changed, Gate: &Gate{WaitingSince: ago(5)}}},
		{"a pull request with no time, that changed 4 hours ago", Job{State: PRReady, UpdatedAt: *ago(4)}},
		{"a gate with no time, that changed 3 hours ago", Job{State: Waiting, UpdatedAt: *ago(3)}},
		{"a pull request that is open for 2 hours", Job{State: PRReady, UpdatedAt: changed, PRStateAt: ago(2)}},
		{"a failure of an hour ago", Job{State: Failed, UpdatedAt: *ago(1)}},
		{"a failure of 6 hours ago, with an older pull request", Job{State: Failed, UpdatedAt: *ago(6), PRStateAt: ago(100)}},
		{"a failure of 6 days ago", Job{State: Failed, UpdatedAt: *ago(6 * 24)}},
	}
	for i, one := range order {
		for j, other := range order {
			got := CompareInInbox(one.job, other.job)
			if (got < 0) != (i < j) || (got > 0) != (i > j) {
				t.Errorf("CompareInInbox(%s, %s) = %d, want the sign of %d", one.name, other.name, got, i-j)
			}
		}
	}
}

func TestAJobWaitsSinceItStoppedForAPersonOrFailed(t *testing.T) {
	stopped, changed := at(now.Add(-5*time.Hour)), now.Add(-time.Hour)
	for name, test := range map[string]struct {
		job            Job
		waitsForChecks bool
		want           *time.Time
	}{
		"at a gate":                                {Job{State: Waiting, Gate: &Gate{WaitingSince: stopped}}, false, stopped},
		"at a gate with no time":                   {Job{State: Waiting, Gate: &Gate{Step: "approve"}}, false, &changed},
		"waiting with no gate":                     {Job{State: Waiting}, false, &changed},
		"at a gate with an older pull request":     {Job{State: Waiting, Gate: &Gate{WaitingSince: stopped}, PRStateAt: at(t0)}, false, stopped},
		"a ready pull request":                     {Job{State: PRReady, PRStateAt: stopped}, false, stopped},
		"a ready pull request with no time":        {Job{State: PRReady}, false, &changed},
		"a ready pull request after a gate":        {Job{State: PRReady, PRStateAt: stopped, Gate: &Gate{Decision: Approved, WaitingSince: at(t0)}}, false, stopped},
		"a pull request that waits for its checks": {Job{State: PRReady, PRStateAt: stopped}, true, nil},
		"failed":                     {Job{State: Failed}, false, &changed},
		"failed with a pull request": {Job{State: Failed, PRStateAt: stopped}, false, &changed},
		"failed after a gate":        {Job{State: Failed, Gate: &Gate{Decision: Approved, WaitingSince: stopped}}, false, &changed},
		"a held push":                {Job{State: Failed, PushHeld: &PushHeld{Step: "publish"}}, false, &changed},
		"over its budget":            {Job{State: Failed, OverBudget: &runnerv1.OverBudget{}}, false, &changed},
		"working":                    {Job{State: Working}, false, nil},
		"working after a gate":       {Job{State: Working, Gate: &Gate{Decision: Approved, WaitingSince: stopped}}, false, nil},
		"done":                       {Job{State: Done, PRStateAt: stopped}, false, nil},
		"cancelled":                  {Job{State: Cancelled, Gate: &Gate{Decision: Denied, WaitingSince: stopped}}, false, nil},

		"the pull request of an eval job": {Job{State: PRReady, Eval: true, PRStateAt: stopped}, false, nil},
		"an eval job at a gate":           {Job{State: Waiting, Eval: true, Gate: &Gate{WaitingSince: stopped}}, false, stopped},
		"an eval job that failed":         {Job{State: Failed, Eval: true}, false, &changed},
	} {
		t.Run(name, func(t *testing.T) {
			test.job.UpdatedAt = changed
			got := test.job.WaitsSince(test.waitsForChecks)
			if (got == nil) != (test.want == nil) || got != nil && !got.Equal(*test.want) {
				t.Errorf("the job waits since %v, want %v", got, test.want)
			}
		})
	}
}

func TestOnlyAJobThatNeedsAPersonOrFailedWaits(t *testing.T) {
	for _, state := range States {
		for _, waits := range []bool{false, true} {
			group := Job{State: state}.Group(waits)
			want := group == GroupNeedsPerson || group == GroupFailed
			if got := (Job{State: state, UpdatedAt: now}).WaitsSince(waits); (got != nil) != want {
				t.Errorf("a job that is %s, waits for checks = %v: it waits since %v, want a time = %v", state, waits, got, want)
			}
		}
	}
}

func TestTheInboxIsInTheOrderOfTheTimeThatEachJobWaitsSince(t *testing.T) {
	var needPerson, failed []Job
	for i := range 6 {
		early, late := at(t0.Add(time.Duration(i)*time.Hour)), t0.Add(time.Duration(12-i)*time.Hour)
		needPerson = append(needPerson,
			Job{State: Waiting, UpdatedAt: late, Gate: &Gate{WaitingSince: early}},
			Job{State: PRReady, UpdatedAt: late, PRStateAt: early},
			Job{State: Waiting, UpdatedAt: *early},
			Job{State: PRReady, UpdatedAt: *early})
		failed = append(failed, Job{State: Failed, UpdatedAt: late, PRStateAt: early})
	}
	check := func(group []Job, order int) {
		for _, one := range group {
			for _, other := range group {
				since, otherSince := one.WaitsSince(false), other.WaitsSince(false)
				if since == nil || otherSince == nil {
					t.Fatalf("a job that is %s waits since %v and one that is %s since %v, want both times", one.State, since, other.State, otherSince)
				}
				if got, want := CompareInInbox(one, other), order*since.Compare(*otherSince); got != want {
					t.Errorf("CompareInInbox of a job that is %s and waits since %v, and one that is %s and waits since %v = %d, want %d", one.State, since, other.State, otherSince, got, want)
				}
			}
		}
	}
	check(needPerson, 1)
	check(failed, -1)
}

func TestTheInboxHasAnEvalJobOnlyAtItsGateOrAfterItsFailure(t *testing.T) {
	for _, state := range States {
		for _, waits := range []bool{false, true} {
			for _, age := range []time.Duration{0, FailedInInbox, FailedInInbox + time.Second} {
				want := state == Waiting || state == Failed && age <= FailedInInbox
				job := Job{State: state, Eval: true, PRNumber: 42, PRState: PROpen, UpdatedAt: now.Add(-age)}
				if got := job.InInbox(waits, now); got != want {
					t.Errorf("an eval job that is %s, waits for checks = %v, and changed %s ago: in the inbox = %v, want %v", state, waits, age, got, want)
				}
			}
		}
	}
}
