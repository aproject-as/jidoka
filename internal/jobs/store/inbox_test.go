package jobstore

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/factory"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/jobstest"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/ship"
)

const day = 24 * time.Hour

type inboxStore struct {
	*Store
	now   time.Time
	names map[string]string
}

func openInbox(t *testing.T) *inboxStore {
	t.Helper()
	store := &inboxStore{Store: openStore(t), now: time.Date(2026, 6, 20, 12, 0, 0, 0, time.UTC), names: map[string]string{}}
	store.at(0)
	return store
}

func (s *inboxStore) at(ago time.Duration) { s.SetClock(func() time.Time { return s.now.Add(-ago) }) }

func (s *inboxStore) add(t *testing.T, name string, ago time.Duration, event jobs.Event) record.Job {
	t.Helper()
	return s.addIn(t, "owner/repo", "web", name, ago, event)
}

func (s *inboxStore) addIn(t *testing.T, repo, origin, name string, ago time.Duration, event jobs.Event) record.Job {
	t.Helper()
	s.at(ago)
	defer s.at(0)
	work := request("api:" + name)
	work.Repo, work.Origin = repo, origin
	job, _, err := s.CreateJob(t.Context(), work)
	if err != nil {
		t.Fatal(err)
	}
	s.names[job.ID] = name
	if event != nil {
		if _, ok, err := s.apply(t.Context(), job.ID, event); err != nil || !ok {
			t.Fatalf("%s: apply = %v, %v", name, ok, err)
		}
	}
	return reload(t, s.Store, job.ID)
}

func (s *inboxStore) inbox(t *testing.T, filter record.JobFilter, readable jobs.Repos) (record.JobPage, []string) {
	t.Helper()
	page, err := s.ListInboxJobs(t.Context(), filter, readable)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(page.Jobs))
	for _, job := range page.Jobs {
		names = append(names, s.names[job.ID])
	}
	return page, names
}

func review(number int, watch string) jobs.Event {
	return jobstest.RunEnd{State: jobs.PRReady, PRNumber: number, Shipping: watch}.Ended()
}

func heldPush() jobs.Event {
	ended := jobstest.EndedAs(jobs.Failed)
	ended.PushHeld = &jobs.PushHeld{Step: "publish", Findings: []string{"changes the protected path go.mod"}}
	return ended
}

func requireNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s has\n%q, want\n%q", what, got, want)
	}
}

func TestTheInboxHasWhatNeedsAPersonThenWhatFailed(t *testing.T) {
	store := openInbox(t)
	store.add(t, "failed yesterday", day, moveTo(jobs.Failed))
	store.add(t, "gate of an hour ago", time.Hour, moveTo(jobs.Waiting))
	store.add(t, "queued", time.Hour, nil)
	store.add(t, "waits for its checks", 2*day, review(1, `{"head":"abc"}`))
	store.add(t, "held for a person", 10*day, review(2, `{"head":"abc","hold":"A person decides"}`))
	store.add(t, "failed an hour ago", time.Hour, moveTo(jobs.Failed))
	store.add(t, "not watched", 3*day, review(3, ""))
	store.add(t, "gate of a month ago", 30*day, moveTo(jobs.Waiting))
	store.add(t, "done", time.Hour, moveTo(jobs.Done))
	store.add(t, "cancelled", time.Hour, moveTo(jobs.Cancelled))
	store.add(t, "push held", 2*day, heldPush())
	store.add(t, "failed a month ago", 30*day, moveTo(jobs.Failed))

	page, names := store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
	requireNames(t, "the inbox", names, []string{
		"gate of a month ago", "held for a person", "not watched", "gate of an hour ago",
		"failed an hour ago", "failed yesterday", "push held",
	})
	if page.Total != 7 || page.HasMore || page.Limit != record.DefaultJobLimit || page.Offset != 0 || page.DoneTotal != nil || page.DoneLimit != nil {
		t.Errorf("page = total=%d has_more=%v limit=%d offset=%d done_total=%v done_limit=%v, want 7 jobs, no more, and nothing of the board",
			page.Total, page.HasMore, page.Limit, page.Offset, page.DoneTotal, page.DoneLimit)
	}
	list, err := store.ListJobsPage(t.Context(), record.JobFilter{}, jobs.EveryRepo())
	if err != nil {
		t.Fatal(err)
	}
	if page.Counts != list.Counts || page.Counts.NeedsPerson != 4 || page.Counts.Failed != 4 || !slices.Equal(page.Sources, list.Sources) {
		t.Errorf("counts = %+v, sources = %q, want those of the list, %+v and %q", page.Counts, page.Sources, list.Counts, list.Sources)
	}
}

func TestTheInboxCutsNothingAtTwentyEndedJobs(t *testing.T) {
	store := openInbox(t)
	store.add(t, "push held", 5*day, heldPush())
	want := []string{}
	for i := range 25 {
		store.add(t, fmt.Sprint("done ", i), time.Duration(i+1)*time.Minute, moveTo(jobs.Done))
		store.add(t, fmt.Sprint("cancelled ", i), time.Duration(i+1)*time.Minute, moveTo(jobs.Cancelled))
		name := fmt.Sprint("failed ", i)
		store.add(t, name, time.Duration(i+1)*time.Hour, moveTo(jobs.Failed))
		want = append(want, name)
	}
	page, names := store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
	requireNames(t, "the inbox", names, append(want, "push held"))
	if page.Total != 26 || page.HasMore {
		t.Errorf("total = %d, has_more = %v, want 26 and no more", page.Total, page.HasMore)
	}
}

func TestAFailureLeavesTheInboxAfterSevenDaysOnTheClockOfTheStore(t *testing.T) {
	store := openInbox(t)
	store.add(t, "gate", 8*day, moveTo(jobs.Waiting))
	store.add(t, "of seven days", 7*day, moveTo(jobs.Failed))
	store.add(t, "of seven days and a second", 7*day+time.Second, moveTo(jobs.Failed))
	page, names := store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
	requireNames(t, "the inbox", names, []string{"gate", "of seven days"})
	if page.Total != 2 || page.Counts.Failed != 2 {
		t.Errorf("total = %d, failed = %d, want 2 in the inbox, and both failures in the counts", page.Total, page.Counts.Failed)
	}

	store.now = store.now.Add(time.Second)
	_, names = store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
	requireNames(t, "the inbox a second later", names, []string{"gate"})
}

func TestAJobMovesInAndOutOfTheInboxAsItsStateChanges(t *testing.T) {
	store := openInbox(t)
	job := store.add(t, "job", time.Hour, review(7, `{"head":"abc"}`))
	inbox := func(when string, want ...string) {
		t.Helper()
		_, names := store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
		requireNames(t, "the inbox "+when, names, slices.Concat([]string{}, want))
	}
	inbox("while the job waits for its checks")
	if _, ok, err := store.SetShipping(t.Context(), job, record.Shipped{Message: "Left open: a required check did not run.", At: store.now}); err != nil || !ok {
		t.Fatalf("SetShipping = %v, %v", ok, err)
	}
	inbox("once Tsune leaves the pull request to a person", "job")
	if _, err := store.Rerun(t.Context(), job.ID, "alice", ""); err != nil {
		t.Fatal(err)
	}
	inbox("while the job runs again")
	if _, _, err := store.apply(t.Context(), job.ID, moveTo(jobs.Failed)); err != nil {
		t.Fatal(err)
	}
	inbox("after the second run failed", "job")
}

func TestTheInboxShowsOnlyWhatTheFilterAndTheAccessLetThrough(t *testing.T) {
	store := openInbox(t)
	const open, secret = "owner/repo", "owner/secret"
	gate := store.addIn(t, open, "web", "open gate", 2*time.Hour, moveTo(jobs.Waiting))
	store.addIn(t, open, "linear", "open failure", time.Hour, moveTo(jobs.Failed))
	store.addIn(t, secret, "web", "secret gate", 3*time.Hour, moveTo(jobs.Waiting))
	store.addIn(t, secret, "linear", "secret failure", 2*time.Hour, moveTo(jobs.Failed))
	everywhere := []string{"secret gate", "open gate", "open failure", "secret failure"}

	for _, test := range []struct {
		name     string
		filter   record.JobFilter
		readable jobs.Repos
		want     []string
	}{
		{"with every repository", record.JobFilter{}, jobs.EveryRepo(), everywhere},
		{"with one readable repository", record.JobFilter{}, jobs.OnlyRepos(open), []string{"open gate", "open failure"}},
		{"with no readable repository", record.JobFilter{}, jobs.Repos{}, nil},
		{"of one repository", record.JobFilter{Repo: secret}, jobs.EveryRepo(), []string{"secret gate", "secret failure"}},
		{"of a repository that is not readable", record.JobFilter{Repo: secret}, jobs.OnlyRepos(open), nil},
		{"of one source", record.JobFilter{Source: "linear"}, jobs.EveryRepo(), []string{"open failure", "secret failure"}},
		{"of the source of the gates", record.JobFilter{Source: "web"}, jobs.EveryRepo(), []string{"secret gate", "open gate"}},
		{"of one state", record.JobFilter{States: []string{string(jobs.Waiting)}}, jobs.EveryRepo(), []string{"secret gate", "open gate"}},
		{"of a state that is never in it", record.JobFilter{States: []string{string(jobs.Done)}}, jobs.EveryRepo(), nil},
		{"of one ID", record.JobFilter{IDPrefix: jobs.IDPrefix(gate.ID)}, jobs.EveryRepo(), []string{"open gate"}},
	} {
		page, names := store.inbox(t, test.filter, test.readable)
		requireNames(t, "the inbox "+test.name, names, test.want)
		if page.Total != len(test.want) {
			t.Errorf("the inbox %s: total = %d, want %d", test.name, page.Total, len(test.want))
		}
		list, err := store.ListJobsPage(t.Context(), test.filter, test.readable)
		if err != nil {
			t.Fatal(err)
		}
		if page.Counts != list.Counts || !slices.Equal(page.Sources, list.Sources) {
			t.Errorf("the inbox %s counts %+v from %q, want %+v from %q as in the list", test.name, page.Counts, page.Sources, list.Counts, list.Sources)
		}
	}
}

func TestAVeryLargeInboxComesInPagesAndSaysThatThereIsMore(t *testing.T) {
	store := openInbox(t)
	want := []string{"older gate", "newer gate"}
	store.add(t, "newer gate", 9*day, moveTo(jobs.Waiting))
	store.add(t, "older gate", 10*day, moveTo(jobs.Waiting))
	for i := range record.MaxJobLimit + 3 {
		name := fmt.Sprint("failed ", i)
		store.add(t, name, time.Duration(i/2+1)*time.Minute, moveTo(jobs.Failed))
		want = append(want, name)
	}
	for _, limit := range []int{0, record.MaxJobLimit + 1} {
		page, names := store.inbox(t, record.JobFilter{Limit: limit}, jobs.EveryRepo())
		if len(names) != record.MaxJobLimit || page.Limit != record.MaxJobLimit || page.Total != len(want) || !page.HasMore {
			t.Errorf("limit %d: %d jobs, limit=%d total=%d has_more=%v, want 200 of %d and more", limit, len(names), page.Limit, page.Total, page.HasMore, len(want))
		}
	}

	var found []string
	for offset := 0; ; offset += 50 {
		page, names := store.inbox(t, record.JobFilter{Limit: 50, Offset: offset}, jobs.EveryRepo())
		if page.Offset != offset || page.HasMore != (offset+50 < len(want)) {
			t.Fatalf("the page from %d: offset=%d has_more=%v, want has_more=%v", offset, page.Offset, page.HasMore, offset+50 < len(want))
		}
		found = append(found, names...)
		if !page.HasMore {
			break
		}
	}
	if len(found) < 2 {
		t.Fatalf("the pages have %d jobs, want %d", len(found), len(want))
	}
	requireNames(t, "the start of the pages", found[:2], want[:2])
	slices.Sort(found)
	slices.Sort(want)
	requireNames(t, "all pages together", found, want)
	if page, names := store.inbox(t, record.JobFilter{Offset: 1000}, jobs.EveryRepo()); len(names) != 0 || page.Total != len(want) || page.HasMore {
		t.Errorf("a page after the end: %d jobs, total=%d has_more=%v, want none of %d", len(names), page.Total, page.HasMore, len(want))
	}
}

func TestTheIDOrdersTheJobsOfTheInboxThatHaveTheSameTime(t *testing.T) {
	store := openInbox(t)
	var gates, failures []string
	for i := range 8 {
		gates = append(gates, store.add(t, fmt.Sprint("gate ", i), time.Hour, moveTo(jobs.Waiting)).ID)
		failures = append(failures, store.add(t, fmt.Sprint("failed ", i), time.Hour, moveTo(jobs.Failed)).ID)
	}
	slices.Sort(gates)
	slices.Sort(failures)
	page, _ := store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
	ids := make([]string, 0, len(page.Jobs))
	for _, job := range page.Jobs {
		ids = append(ids, job.ID)
	}
	requireNames(t, "the inbox", ids, slices.Concat(gates, failures))
}

func TestTheInboxReadsEachStateThatTheRuleLetsIn(t *testing.T) {
	store := openInbox(t)
	want := map[string]bool{}
	for i, state := range jobs.States {
		events := map[string]jobs.Event{"": moveTo(state)}
		if state == jobs.PRReady {
			events = map[string]jobs.Event{", for a person": review(i+1, ""), ", for its checks": review(i+1, `{"head":"abc"}`)}
		}
		for what, event := range events {
			for _, ago := range []time.Duration{time.Hour, 8 * day} {
				job := store.add(t, fmt.Sprintf("%s%s, %s ago", state, what, ago), ago, event)
				if job.State != state {
					t.Fatalf("the job is %s, want %s", job.State, state)
				}
				if job.InInbox(ship.StoredWatchWaits(job.Shipping), store.now) {
					want[store.names[job.ID]] = true
				}
			}
		}
	}
	_, names := store.inbox(t, record.JobFilter{}, jobs.EveryRepo())
	slices.Sort(names)
	requireNames(t, "the inbox", names, slices.Sorted(maps.Keys(want)))
}

func (s *inboxStore) addEval(t *testing.T, name string, ago time.Duration, event jobs.Event) record.Job {
	t.Helper()
	s.at(ago)
	defer s.at(0)
	snapshot := factory.NewStore(s.db, s.Store).ForRun("hash-1", []byte("candidate factory"))
	job, _, err := s.CreateJob(t.Context(), evalRequest("eval:"+name, "j_replayed", snapshot))
	if err != nil {
		t.Fatal(err)
	}
	s.names[job.ID] = name
	if _, ok, err := s.apply(t.Context(), job.ID, event); err != nil || !ok {
		t.Fatalf("%s: apply = %v, %v", name, ok, err)
	}
	return reload(t, s.Store, job.ID)
}

func TestAnEvalJobWithAPullRequestAsksNobody(t *testing.T) {
	store := openInbox(t)
	store.add(t, "job of a person", 3*day, review(1, ""))
	replay := store.addEval(t, "eval with a pull request", 2*day, review(2, ""))
	if replay.State != jobs.PRReady || !replay.Eval {
		t.Fatalf("the eval job is %s, eval = %v, want one with its pull request ready", replay.State, replay.Eval)
	}
	store.addEval(t, "eval at a gate", day, moveTo(jobs.Waiting))
	store.addEval(t, "eval that failed", time.Hour, moveTo(jobs.Failed))
	store.addEval(t, "eval that is done", time.Hour, moveTo(jobs.Done))

	for origin, want := range map[string]struct {
		inbox       []string
		needsPerson int
	}{
		"":                {[]string{"job of a person", "eval at a gate", "eval that failed"}, 2},
		"web":             {[]string{"job of a person"}, 1},
		record.OriginEval: {[]string{"eval at a gate", "eval that failed"}, 1},
	} {
		filter := record.JobFilter{Source: origin}
		inbox, names := store.inbox(t, filter, jobs.OnlyRepos("owner/repo"))
		requireNames(t, fmt.Sprintf("the inbox of the jobs from %q", origin), names, want.inbox)
		list, err := store.ListJobsPage(t.Context(), filter, jobs.OnlyRepos("owner/repo"))
		if err != nil {
			t.Fatal(err)
		}
		board, err := store.ListBoardJobs(t.Context(), filter, jobs.OnlyRepos("owner/repo"), 0)
		if err != nil {
			t.Fatal(err)
		}
		if inbox.Total != len(want.inbox) {
			t.Errorf("the inbox of the jobs from %q says that it has %d jobs, want %d", origin, inbox.Total, len(want.inbox))
		}
		for view, counts := range map[string]record.FilterCounts{"inbox": inbox.Counts, "list": list.Counts, "board": board.Counts} {
			if counts.NeedsPerson != want.needsPerson {
				t.Errorf("the %s of the jobs from %q counts %d that need a person, want %d", view, origin, counts.NeedsPerson, want.needsPerson)
			}
		}
	}
}
