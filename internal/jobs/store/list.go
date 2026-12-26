package jobstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/tsune/internal/ship"
)

const maxListedJobs = record.DefaultJobLimit

// The jobs that have a run running are not in the jobs' tables. So the runs
// store names them, and the filter hands them to the statement.
type match struct {
	states    string
	running   string
	everyRepo int64
	repos     string
	origin    string
	idPrefix  string
}

func newMatch(filter record.JobFilter, readable jobs.Repos, running map[string]bool) match {
	repos := readable.In(filter.Repo)
	states := make([]string, 0, len(filter.States)+1)
	if filter.State != "" {
		states = append(states, filter.State)
	}
	states = append(states, filter.States...)
	return match{
		states:    names(states),
		running:   names(slices.Sorted(maps.Keys(running))),
		everyRepo: flag(repos.Every()),
		repos:     names(repos.Names()),
		origin:    filter.Source,
		idPrefix:  string(filter.IDPrefix),
	}
}

func jobSummary(ctx context.Context, q queries, m match) (record.FilterCounts, []string, error) {
	var counts record.FilterCounts
	states, err := q.CountJobsByState(ctx, sqlitedb.CountJobsByStateParams{Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin})
	if err != nil {
		return counts, nil, err
	}
	for _, found := range states {
		n, running := int(found.Total), int(found.Running)
		switch jobs.State(found.State) {
		case jobs.Working:
			counts.Running += running
			counts.Queued += n - running
		case jobs.Waiting:
			counts.Waiting += n
		case jobs.PRReady, jobs.Done:
			counts.Done += n
		case jobs.Cancelled:
			counts.Cancelled += n
		default:
			counts.Failed += n
		}
		if state := jobs.State(found.State); state != jobs.PRReady && (jobs.Job{State: state}).Group(false) == jobs.GroupNeedsPerson {
			counts.NeedsPerson += n
		}
	}
	watches, err := q.ListShippingInState(ctx, sqlitedb.ListShippingInStateParams{State: string(jobs.PRReady), EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin})
	if err != nil {
		return counts, nil, err
	}
	for _, watch := range watches {
		job := jobs.Job{State: jobs.PRReady, Eval: watch.Source == record.OriginEval}
		if job.Group(ship.StoredWatchWaits(watch.Shipping.String)) == jobs.GroupNeedsPerson {
			counts.NeedsPerson++
		}
	}

	sources, err := q.ListJobOrigins(ctx, sqlitedb.ListJobOriginsParams{EveryRepo: m.everyRepo, Repos: m.repos})
	if err != nil {
		return counts, nil, err
	}
	if sources == nil {
		sources = []string{}
	}
	return counts, sources, nil
}

func pageBounds(filter record.JobFilter) (limit, offset int) {
	limit = filter.Limit
	if limit <= 0 {
		limit = record.DefaultJobLimit
	}
	return min(limit, record.MaxJobLimit), max(filter.Offset, 0)
}

// ListJobsPage lists and counts only jobs in the readable repositories.
func (s *Store) ListJobsPage(ctx context.Context, filter record.JobFilter, readable jobs.Repos) (record.JobPage, error) {
	limit, offset := pageBounds(filter)
	var page record.JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		// The runs are read in the same snapshot as the jobs, so the
		// totals, the page and the queued and running counts agree.
		running, err := runningJobIDs(ctx, tx)
		if err != nil {
			return err
		}
		m := newMatch(filter, readable, running)
		total, err := tx.CountJobs(ctx, sqlitedb.CountJobsParams{States: m.states, Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix})
		if err != nil {
			return err
		}

		var rows []jobRow
		if filter.Sort == "updated" {
			rows, err = tx.ListJobsLastUpdated(ctx, sqlitedb.ListJobsLastUpdatedParams{
				States: m.states, Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix, PageLimit: int64(limit), PageOffset: int64(offset),
			})
		} else {
			rows, err = tx.ListJobsNewestCreated(ctx, sqlitedb.ListJobsNewestCreatedParams{
				States: m.states, Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix, PageLimit: int64(limit), PageOffset: int64(offset),
			})
		}
		found, err := toJobs(rows, err)
		if err != nil {
			return err
		}

		counts, sources, err := jobSummary(ctx, tx, m)
		if err != nil {
			return err
		}
		page = record.JobPage{
			Jobs:    found,
			Total:   int(total),
			Limit:   limit,
			Offset:  offset,
			HasMore: offset+len(found) < int(total),
			Counts:  counts,
			Sources: sources,
		}
		return nil
	})
	if err != nil {
		return record.JobPage{}, err
	}
	return page, nil
}

// ListBoardJobs returns every matching active job, plus at most doneLimit
// finished jobs. All of them, and every count, are in the readable repositories.
func (s *Store) ListBoardJobs(ctx context.Context, filter record.JobFilter, readable jobs.Repos, doneLimit int) (record.JobPage, error) {
	if doneLimit <= 0 {
		doneLimit = record.DefaultBoardDoneLimit
	}
	if doneLimit > record.MaxJobLimit {
		doneLimit = record.MaxJobLimit
	}

	var page record.JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		running, err := runningJobIDs(ctx, tx)
		if err != nil {
			return err
		}
		m := newMatch(filter, readable, running)
		active, err := toJobs(tx.ListActiveJobs(ctx, sqlitedb.ListActiveJobsParams{States: m.states, Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix}))
		if err != nil {
			return err
		}

		doneTotal, err := tx.CountFinishedJobs(ctx, sqlitedb.CountFinishedJobsParams{States: m.states, Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix})
		if err != nil {
			return err
		}
		done, err := toJobs(tx.ListFinishedJobs(ctx, sqlitedb.ListFinishedJobsParams{
			States: m.states, Running: m.running, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix, PageLimit: int64(doneLimit),
		}))
		if err != nil {
			return err
		}

		counts, sources, err := jobSummary(ctx, tx, m)
		if err != nil {
			return err
		}

		combined := make([]record.Job, 0, len(active)+len(done))
		combined = append(combined, active...)
		combined = append(combined, done...)
		finished := int(doneTotal)
		page = record.JobPage{
			Jobs:      combined,
			Total:     len(active) + finished,
			Limit:     doneLimit,
			Offset:    0,
			HasMore:   finished > len(done),
			DoneTotal: &finished,
			DoneLimit: &doneLimit,
			Counts:    counts,
			Sources:   sources,
		}
		return nil
	})
	if err != nil {
		return record.JobPage{}, err
	}
	return page, nil
}

// ListInboxJobs returns a page of the jobs in the inbox at the time of the store's clock. All of them,
// and every count, are in the readable repositories.
func (s *Store) ListInboxJobs(ctx context.Context, filter record.JobFilter, readable jobs.Repos) (record.JobPage, error) {
	limit, offset := pageBounds(filter)
	now := s.now()
	var page record.JobPage
	err := s.inTxReadOnly(ctx, func(tx transaction) error {
		running, err := runningJobIDs(ctx, tx)
		if err != nil {
			return err
		}
		m := newMatch(filter, readable, running)
		inbox, err := toJobs(tx.ListInboxCandidates(ctx, sqlitedb.ListInboxCandidatesParams{
			FailedSince: database.Stamp(now.Add(-jobs.FailedInInbox)), States: m.states, EveryRepo: m.everyRepo, Repos: m.repos, Origin: m.origin, IDPrefix: m.idPrefix,
		}))
		if err != nil {
			return err
		}
		inbox = slices.DeleteFunc(inbox, func(job record.Job) bool { return !job.InInbox(ship.StoredWatchWaits(job.Shipping), now) })
		slices.SortFunc(inbox, func(one, other record.Job) int {
			return cmp.Or(jobs.CompareInInbox(one.Job, other.Job), strings.Compare(one.ID, other.ID))
		})

		counts, sources, err := jobSummary(ctx, tx, m)
		if err != nil {
			return err
		}
		start := min(offset, len(inbox))
		end := min(start+limit, len(inbox))
		page = record.JobPage{
			Jobs:    inbox[start:end],
			Total:   len(inbox),
			Limit:   limit,
			Offset:  offset,
			HasMore: end < len(inbox),
			Counts:  counts,
			Sources: sources,
		}
		return nil
	})
	if err != nil {
		return record.JobPage{}, err
	}
	return page, nil
}

// ListJobs lists jobs of every repository, whoever may read them.
func (s *Store) ListJobs(ctx context.Context, filter record.JobFilter) ([]record.Job, error) {
	page, err := s.ListJobsPage(ctx, filter, jobs.EveryRepo())
	if err != nil {
		return nil, err
	}
	return page.Jobs, nil
}
