package jobstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/jobs/store/internal/sqlitedb"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

const (
	maxAction  = 200
	maxPartial = 4 << 10
)

// partial is the step's stdout after its last newline. An output event ends
// wherever a pipe read ended, not at the end of a line. It is bytes and not
// text, since that can be inside a character, and an agent can print anything.
type liveProgress struct {
	step, stepStartedAt, action string
	partial                     []byte
	changed                     bool
}

func (p *liveProgress) note(event runnerv1.RunEvent) {
	switch {
	case event.Type == "step.started":
		name, _ := strings.CutPrefix(event.Message, "name=")
		p.step = storableText(name)
		p.stepStartedAt, p.action, p.partial, p.changed = event.Time, "", nil, true
	case event.Type == "process.output" && event.Encoding == "base64" && (event.Stream == "" || event.Stream == "stdout"):
		data, err := base64.StdEncoding.DecodeString(event.Data)
		if err != nil {
			return
		}
		output := append(p.partial, data...)
		end := bytes.LastIndexByte(output, '\n')
		if action := lastAction(string(output[:end+1])); action != "" {
			p.action = action
		}
		p.partial = output[end+1:]
		if len(p.partial) > maxPartial {
			p.partial = nil
		}
		p.changed = true
	}
}

// storableText is text without what PostgreSQL refuses in a TEXT column: NULs
// and bytes that are not UTF-8.
func storableText(text string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\x00", "")
}

func lastAction(text string) string {
	found := ""
	for _, line := range strings.Split(text, "\n") {
		if text, ok := strings.CutPrefix(strings.TrimRight(line, "\r"), contract.ActionPrefix); ok && storableText(text) == text {
			found = strings.TrimSpace(text)
		}
	}
	if runes := []rune(found); len(runes) > maxAction {
		found = string(runes[:maxAction-1]) + "…"
	}
	return found
}

func loadProgress(ctx context.Context, q queries, runID string) (liveProgress, error) {
	row, err := q.GetProgress(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return liveProgress{}, nil
	}
	return liveProgress{step: row.Step, stepStartedAt: row.StepStartedAt.String, action: row.Action, partial: row.Partial}, err
}

func saveProgress(ctx context.Context, q queries, runID string, p liveProgress) error {
	if !p.changed {
		return nil
	}
	partial := p.partial
	if partial == nil {
		partial = []byte{} // nil would be stored as NULL
	}
	return q.UpsertProgress(ctx, sqlitedb.UpsertProgressParams{
		Run:           runID,
		Step:          p.step,
		StepStartedAt: sql.NullString{String: p.stepStartedAt, Valid: p.stepStartedAt != ""},
		Action:        p.action,
		Partial:       partial,
	})
}

func (s *Store) RunProgress(ctx context.Context, runID string) (record.Progress, error) {
	row, err := s.pool.GetProgress(ctx, runID)
	if errors.Is(err, sql.ErrNoRows) {
		return record.Progress{}, nil
	}
	return record.Progress{Step: row.Step, StepStartedAt: database.ParseTime(row.StepStartedAt), Action: row.Action}, err
}

func EventStepName(event runnerv1.RunEvent) (string, bool) {
	if event.Type != "step.started" {
		return "", false
	}
	if name, ok := strings.CutPrefix(event.Message, "name="); ok && name != "" {
		return name, true
	}
	return "step", true
}

func (s *Store) StepAt(ctx context.Context, runID string, atSeq int64) (string, error) {
	if atSeq <= 0 {
		return "", nil
	}
	bodies, err := s.pool.ListStepEventsUpTo(ctx, sqlitedb.ListStepEventsUpToParams{Run: runID, UpTo: atSeq})
	if err != nil {
		return "", err
	}
	for _, body := range bodies {
		var event runnerv1.RunEvent
		if json.Unmarshal([]byte(body), &event) != nil {
			continue
		}
		if name, ok := EventStepName(event); ok {
			return name, nil
		}
	}
	return "", nil
}
