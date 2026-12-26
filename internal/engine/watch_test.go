package engine_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/engine"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

func TestTheHoldIsWhatTsuneSaidLast(t *testing.T) {
	held := record.Job{Job: jobs.Job{State: jobs.PRReady, PRNumber: 7}}
	entries := []record.Entry{
		{Kind: record.EntryReport, Body: "pr_ready: Left open: auto-merge is off. https://forge.test/pr/7"},
		{Kind: record.EntryComment, Body: "Looks fine to me."},
	}
	if got := engine.HoldOf(held, entries); got != "Left open: auto-merge is off. https://forge.test/pr/7" {
		t.Fatalf("hold = %q, want the run's report without its outcome", got)
	}
	looked := append(slices.Clone(entries), record.Entry{Kind: record.EntryMessage, Body: "Left open: Tripwire: modifies CI workflow .github/workflows/ci.yml. https://forge.test/pr/7"})
	if got := engine.HoldOf(held, looked); !strings.HasPrefix(got, "Left open: Tripwire:") {
		t.Fatalf("hold = %q, want the look's message", got)
	}
	waiting := held
	waiting.Shipping = `{"head":"abc"}`
	if got := engine.HoldOf(waiting, looked); got != "" {
		t.Fatalf("hold = %q for a pull request that waits for its checks", got)
	}
	replay := held
	replay.Eval = true
	if got := engine.HoldOf(replay, looked); got != "" {
		t.Fatalf("hold = %q for the pull request of an eval job, which Tsune closes", got)
	}
}
