package jobs

// Group is what a job needs next. Each interface shows the group and has no rule of its own.
type Group string

const (
	GroupNeedsPerson Group = "needs_person"
	GroupFailed      Group = "failed"
	GroupWorking     Group = "working"
	GroupEnded       Group = "ended"
)

// Group is the group of the job. Only a job with a pull request can wait for checks. Tsune closes the
// pull request of an eval job, so that one needs nobody.
func (j Job) Group(waitsForChecks bool) Group {
	switch j.State {
	case Waiting:
		return GroupNeedsPerson
	case PRReady:
		if waitsForChecks || j.Eval {
			return GroupWorking
		}
		return GroupNeedsPerson
	case Working:
		return GroupWorking
	case Done, Cancelled:
		return GroupEnded
	default:
		return GroupFailed
	}
}
