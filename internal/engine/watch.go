package engine

import (
	"strings"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/ship"
)

// WaitsForChecks says that Tsune will merge the pull request of a job once its checks pass.
func WaitsForChecks(job record.Job) bool {
	return job.State == jobs.PRReady && ship.StoredWatchWaits(job.Shipping)
}

// HoldOf is why Tsune left the pull request of a job to a person.
func HoldOf(job record.Job, entries []record.Entry) string {
	if job.State != jobs.PRReady || job.Group(WaitsForChecks(job)) != jobs.GroupNeedsPerson {
		return ""
	}
	for i := len(entries) - 1; i >= 0; i-- {
		switch entries[i].Kind {
		case record.EntryMessage:
			return entries[i].Body
		case record.EntryReport:
			if _, summary, found := strings.Cut(entries[i].Body, ": "); found {
				return summary
			}
			return entries[i].Body
		}
	}
	return ""
}
