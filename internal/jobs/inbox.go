package jobs

import "time"

// FailedInInbox is how long a failed job stays in the inbox.
const FailedInInbox = 7 * 24 * time.Hour

// InInbox says whether the inbox shows the job at now.
func (j Job) InInbox(waitsForChecks bool, now time.Time) bool {
	switch GroupOf(j.State, waitsForChecks) {
	case GroupNeedsPerson:
		return true
	case GroupFailed:
		return now.Sub(j.UpdatedAt) <= FailedInInbox
	default:
		return false
	}
}

// CompareInInbox orders two jobs of the inbox. The jobs that need a person come first, the one that
// waits longest first. After them come the failed jobs, the newest failure first. Both jobs must be in
// the inbox, because any other job has no time.
func CompareInInbox(one, other Job) int {
	oneFailed, otherFailed := one.inFailed(), other.inFailed()
	since, otherSince := *one.WaitsSince(false), *other.WaitsSince(false)
	switch {
	case oneFailed && otherFailed:
		return otherSince.Compare(since)
	case oneFailed:
		return 1
	case otherFailed:
		return -1
	default:
		return since.Compare(otherSince)
	}
}

func (j Job) inFailed() bool { return GroupOf(j.State, false) == GroupFailed }

// WaitsSince is when the job started to wait for a person, or when it failed. It is nil for a job in
// any other group.
func (j Job) WaitsSince(waitsForChecks bool) *time.Time {
	group := GroupOf(j.State, waitsForChecks)
	switch {
	case group != GroupNeedsPerson && group != GroupFailed:
		return nil
	case j.State == Waiting && j.Gate != nil && j.Gate.WaitingSince != nil:
		return j.Gate.WaitingSince
	case j.State == PRReady && j.PRStateAt != nil:
		return j.PRStateAt
	}
	changed := j.UpdatedAt
	return &changed
}
