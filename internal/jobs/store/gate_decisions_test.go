package jobstore

import (
	"maps"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
)

func decide(t *testing.T, store *Store, job record.Job, decision jobs.GateDecision) record.Job {
	t.Helper()
	var err error
	switch decision {
	case jobs.Approved:
		job, err = store.ApproveGate(t.Context(), job.ID, jobs.GateApproved{By: "alice", NextStep: "deploy"})
	case jobs.SentBack:
		job, err = store.SendBackGate(t.Context(), job.ID, jobs.GateSentBack{By: "alice", Message: "again", ToStep: "plan"})
	case jobs.Denied:
		job, err = store.DenyGate(t.Context(), job.ID, jobs.GateDenied{By: "alice"})
	case jobs.TimedOut:
		job, _, err = store.ExpireGate(t.Context(), job.ID, store.now().Add(2*time.Hour))
	}
	if err != nil {
		t.Fatalf("%s: %v", decision, err)
	}
	return job
}

func TestGateDecisionsNameTheRunThatStoppedAtTheGate(t *testing.T) {
	store := openStore(t)
	timeout := store.now().Add(time.Hour)
	gate := jobs.Gate{Step: "approve", TimeoutAt: &timeout}
	want, ids := map[string]map[string]jobs.GateDecision{}, []string{}
	for key, decisions := range map[string][]jobs.GateDecision{
		"api:denied":  {jobs.SentBack, jobs.Approved, jobs.SentBack, jobs.Denied},
		"api:expired": {jobs.Approved, jobs.TimedOut},
		"api:waits":   {jobs.SentBack, ""},
		"api:new":     nil,
	} {
		job := createJob(t, store, key)
		for _, decision := range decisions {
			paused, run := pauseAtGate(t, store, job, gate, nil, true)
			job = paused
			if decision == "" {
				continue
			}
			if _, err := store.Reply(t.Context(), job.ID, "bob", "", []jobs.Comment{{Body: "a word before the decision"}}); err != nil {
				t.Fatal(err)
			}
			job = decide(t, store, job, decision)
			if want[job.ID] == nil {
				want[job.ID] = map[string]jobs.GateDecision{}
			}
			want[job.ID][run.ID] = decision
		}
		ids = append(ids, job.ID)
	}
	other, _ := pauseAtGate(t, store, createJob(t, store, "api:other"), gate, nil, true)
	decide(t, store, other, jobs.Approved)

	got, err := store.GateDecisions(t.Context(), ids...)
	if err != nil || !maps.EqualFunc(got, want, maps.Equal) {
		t.Errorf("decisions = %v, err = %v\nwant        %v", got, err, want)
	}
	if none, err := store.GateDecisions(t.Context()); err != nil || len(none) != 0 {
		t.Errorf("the decisions of no job = %v, err = %v", none, err)
	}
}

func TestGateDecisionsKeepTheNewestOfEachJob(t *testing.T) {
	store := openStore(t)
	var ids []string
	for _, key := range []string{"api:one", "api:two"} {
		job := createJob(t, store, key)
		for _, decision := range []jobs.GateDecision{jobs.SentBack, jobs.Approved} {
			job, _ = pauseAtGate(t, store, job, jobs.Gate{Step: "approve"}, nil, true)
			job = decide(t, store, job, decision)
		}
		ids = append(ids, job.ID)
	}
	rows, err := store.pool.ListGateDecisions(t.Context(), sqlitedb.ListGateDecisionsParams{JobIds: names(ids), Page: 1})
	if err != nil || len(rows) != 2 || rows[0].JobID == rows[1].JobID || rows[0].Type != "gate.approved" || rows[1].Type != "gate.approved" {
		t.Errorf("rows = %v, err = %v, want the approval of each job", rows, err)
	}
}
