package jobs

import "testing"

func TestTheGroupOfAJobSaysWhatItNeedsNext(t *testing.T) {
	for _, test := range []struct {
		state          State
		waitsForChecks bool
		want           Group
	}{
		{Working, false, GroupWorking},
		{Waiting, false, GroupNeedsPerson},
		{PRReady, false, GroupNeedsPerson},
		{PRReady, true, GroupWorking},
		{Done, false, GroupEnded},
		{Failed, false, GroupFailed},
		{Cancelled, false, GroupEnded},

		{Working, true, GroupWorking},
		{Waiting, true, GroupNeedsPerson},
		{Done, true, GroupEnded},
		{Failed, true, GroupFailed},
		{Cancelled, true, GroupEnded},

		{"a state of a newer version", false, GroupFailed},
	} {
		if got := (Job{State: test.state}).Group(test.waitsForChecks); got != test.want {
			t.Errorf("a job that is %s, waits for checks = %v, is in the group %q, want %q", test.state, test.waitsForChecks, got, test.want)
		}
	}
}

func TestEachStateHasAGroupAndOnlyAFailedJobIsInFailed(t *testing.T) {
	for _, state := range States {
		for _, waits := range []bool{false, true} {
			group := Job{State: state}.Group(waits)
			if group == "" {
				t.Errorf("a job that is %s has no group", state)
			}
			if (group == GroupFailed) != (state == Failed) {
				t.Errorf("a job that is %s is in the group %q, so a new state fell through to it", state, group)
			}
		}
	}
}
