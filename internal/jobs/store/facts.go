package jobstore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	eventsv1 "github.com/LeonBerner/tsune/api/events/v1"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
)

// A read that takes repos leaves out every job of another repository.

// Every statement that reads Facts returns the same columns.
type factsRow = sqlitedb.ListJobsMovedSinceRow

func newFacts(row factsRow) record.Facts {
	facts := record.Facts{
		ID:             row.ID,
		Origin:         row.Origin,
		Repo:           row.Repo,
		Pipeline:       row.Agent,
		State:          jobs.State(row.State),
		Automation:     strings.HasPrefix(row.Source, sourceSchedulePrefix),
		PROpenedAt:     database.ParseTime(row.PrOpenedAt),
		FirstReviewAt:  database.ParseTime(row.FirstReviewAt),
		MergedAt:       database.ParseTime(row.MergedAt),
		MergedBy:       jobs.MergedBy(row.MergedBy),
		PRState:        jobs.PRState(row.PrState.String),
		HumanReviews:   int(row.HumanReviews.Int64),
		StewardRetries: int(row.StewardRetries),
		MergeGate:      jobs.MergeGate{Decision: row.MergeGateDecision, Risk: row.MergeGateRisk, Reason: row.MergeGateReason},
		Agreement:      jobs.Agreement{Agreed: int(row.GateAgreed), TooLoose: int(row.GateTooLoose), TooStrict: int(row.GateTooStrict)},
	}
	if created := database.ParseTime(some(row.CreatedAt)); created != nil {
		facts.CreatedAt = *created
	}
	if updated := database.ParseTime(some(row.UpdatedAt)); updated != nil {
		facts.UpdatedAt = *updated
	}
	if row.HumanCommits.Valid {
		count := int(row.HumanCommits.Int64)
		facts.HumanCommits = &count
	}
	return facts
}

func (s *Store) Repos(ctx context.Context) ([]string, error) {
	return s.pool.ListRepos(ctx)
}

func (s *Store) MovedSince(ctx context.Context, since time.Time, repos jobs.Repos) ([]record.Facts, error) {
	rows, err := s.pool.ListJobsMovedSince(ctx, sqlitedb.ListJobsMovedSinceParams{Since: database.Stamp(since), EveryRepo: flag(repos.Every()), Repos: names(repos.Names())})
	if err != nil {
		return nil, err
	}
	found := make([]record.Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(row))
	}
	return found, nil
}

func (s *Store) MergedSince(ctx context.Context, since time.Time, repos jobs.Repos) ([]record.Facts, error) {
	rows, err := s.pool.ListMergedJobs(ctx, sqlitedb.ListMergedJobsParams{Since: database.Stamp(since), EveryRepo: flag(repos.Every()), Repos: names(repos.Names())})
	if err != nil {
		return nil, err
	}
	found := make([]record.Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(factsRow(row)))
	}
	return found, nil
}

func (s *Store) FactsOf(ctx context.Context, ids []string, repos jobs.Repos) ([]record.Facts, error) {
	rows, err := s.pool.ListJobFactsByID(ctx, sqlitedb.ListJobFactsByIDParams{Ids: names(ids), EveryRepo: flag(repos.Every()), Repos: names(repos.Names())})
	if err != nil {
		return nil, err
	}
	found := make([]record.Facts, 0, len(rows))
	for _, row := range rows {
		found = append(found, newFacts(factsRow(row)))
	}
	return found, nil
}

func (s *Store) TouchesOf(ctx context.Context, ids []string) ([]record.HumanTouch, error) {
	rows, err := s.pool.ListTouches(ctx, names(ids))
	if err != nil {
		return nil, err
	}
	found := make([]record.HumanTouch, 0, len(rows))
	for _, row := range rows {
		at := database.ParseTime(some(row.At))
		if at == nil {
			continue
		}
		found = append(found, record.HumanTouch{JobID: row.JobID, Kind: jobs.Touch(row.Kind), At: *at})
	}
	return found, nil
}

func (s *Store) FeedbackRounds(ctx context.Context, ids []string) (map[string]int, error) {
	rows, err := s.pool.ListFeedbackRounds(ctx, names(ids))
	if err != nil {
		return nil, err
	}
	rounds := make(map[string]int, len(rows))
	for _, row := range rows {
		rounds[row.JobID] = int(row.Rounds)
	}
	return rounds, nil
}

func (s *Store) FirstTurns(ctx context.Context, ids []string) (map[string]record.FirstTurn, error) {
	rows, err := s.pool.ListJobMoves(ctx, names(ids))
	if err != nil {
		return nil, err
	}
	turns := map[string]record.FirstTurn{}
	over := map[string]bool{}
	for _, row := range rows {
		if over[row.JobID] {
			continue
		}
		var body struct {
			eventsv1.Move
			Run       string              `json:"run"`
			MergeGate *eventsv1.MergeGate `json:"merge_gate"`
		}
		if err := json.Unmarshal([]byte(row.Body), &body); err != nil {
			return nil, fmt.Errorf("an event of job %s: %w", row.JobID, err)
		}
		turn := turns[row.JobID]
		switch eventsv1.Type(row.Type) {
		case eventsv1.RunStarted:
			turn.Runs = append(turn.Runs, body.Run)
		case eventsv1.RunEnded:
			turn.MergeGate = jobs.MergeGate{}
			if gate := body.MergeGate; gate != nil {
				turn.MergeGate = jobs.MergeGate{Decision: gate.Decision, Risk: gate.Risk, Reason: gate.Reason}
			}
		}
		turns[row.JobID] = turn
		over[row.JobID] = !jobs.State(body.To).InTurn()
	}
	return turns, nil
}

const maxGateDecisions = 1000

var decisionOf = map[eventsv1.Type]jobs.GateDecision{
	eventsv1.GateApproved: jobs.Approved, eventsv1.GateDenied: jobs.Denied,
	eventsv1.GateSentBack: jobs.SentBack, eventsv1.GateTimedOut: jobs.TimedOut,
}

// GateDecisions gives the decisions of each job by the ID of the run that stopped at the gate.
func (s *Store) GateDecisions(ctx context.Context, jobIDs ...string) (map[string]map[string]jobs.GateDecision, error) {
	rows, err := s.pool.ListGateDecisions(ctx, sqlitedb.ListGateDecisionsParams{JobIds: names(jobIDs), Page: maxGateDecisions})
	if err != nil {
		return nil, err
	}
	decisions := map[string]map[string]jobs.GateDecision{}
	for _, row := range rows {
		var ended eventsv1.Ended
		if err := json.Unmarshal([]byte(row.Ended), &ended); err != nil {
			return nil, fmt.Errorf("an event of job %s: %w", row.JobID, err)
		}
		if decisions[row.JobID] == nil {
			decisions[row.JobID] = map[string]jobs.GateDecision{}
		}
		decisions[row.JobID][ended.Run] = decisionOf[eventsv1.Type(row.Type)]
	}
	return decisions, nil
}
