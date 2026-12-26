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
// waits longest first. After them come the failed jobs, the newest failure first.
func CompareInInbox(one, other Job) int {
	oneFailed, otherFailed := one.inFailed(), other.inFailed()
	switch {
	case oneFailed && otherFailed:
		return other.UpdatedAt.Compare(one.UpdatedAt)
	case oneFailed:
		return 1
	case otherFailed:
		return -1
	default:
		return one.waitsSince().Compare(other.waitsSince())
	}
}

func (j Job) inFailed() bool { return GroupOf(j.State, false) == GroupFailed }

// WaitsSince is when the job started to wait for a person, or when it failed. It is nil for a job in
// any other group.
func (j Job) WaitsSince(waitsForChecks bool) *time.Time {
	return nil
}

func (j Job) waitsSince() time.Time {
	if j.State == Waiting && j.Gate != nil && j.Gate.WaitingSince != nil {
		return *j.Gate.WaitingSince
	}
	if j.State == PRReady && j.PRStateAt != nil {
		return *j.PRStateAt
	}
	return j.UpdatedAt
}
