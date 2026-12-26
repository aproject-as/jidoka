package controlplane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/jobs/access"
)

func TestAWatchAsksFirstAboutTheJobThatWaitedLongest(t *testing.T) {
	for _, hanging := range []int{1, 3, 12} {
		t.Run(fmt.Sprintf("%d repositories hang", hanging), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatchedJobs(t)
				var asked []string
				var answers bool
				github := forgetest.New()
				github.PermissionFunc = func(_ context.Context, repo forge.RepoRef, _ forge.Account) (forge.Permission, error) {
					var healthy bool
					w.set(func() { asked, healthy = append(asked, repo.Path()), answers })
					switch {
					case repo.Path() != openRepo:
						time.Sleep(watchAskTime)
					case healthy:
						return forge.PermissionRead, nil
					default:
						time.Sleep(time.Millisecond)
					}
					return "", forge.Classify(forge.Transient, errors.New("no answer"))
				}
				w.api.callers.Access = &access.Checker{People: w, Forges: func() forge.Forges { return forge.Forges{forge.GitHubHost: github} }, Now: time.Now}
				stream := w.watch("dev", nil)
				healthy := w.job(openRepo, "healthy")
				w.change(healthy)
				for i := range hanging {
					w.change(w.job(fmt.Sprintf("owner/slow-%d", i), fmt.Sprint(i)))
				}
				jobs := hanging + 1
				time.Sleep(time.Duration(2*jobs) * watchKeepalive)
				w.set(func() { asked = nil })
				time.Sleep(time.Duration(4*jobs) * watchKeepalive)
				requireNamed(t, "while no repository answers", stream.heard(), map[string]int{})

				w.set(func() {
					if len(asked) < 3*jobs {
						t.Errorf("in %d rounds the stream asks %d times, want each of %d jobs at least three times", 4*jobs, len(asked), jobs)
					}
					for i, repo := range asked {
						if before := asked[max(0, i-jobs+1):i]; slices.Contains(before, repo) {
							t.Errorf("the stream asks about %s again, but another job waits longer; the last questions: %v", repo, before)
							break
						}
					}
					answers = true
				})
				time.Sleep(time.Duration(jobs) * watchKeepalive)
				requireNamed(t, fmt.Sprintf("%d rounds after one repository answers", jobs), stream.close(), map[string]int{healthy: 1})
			})
		})
	}
}

func TestAWatchLosesNoChangeWhenTheDatabaseFails(t *testing.T) {
	for name, fails := range map[string]func(w *watchedJobs, id string, breaks func()){
		"when the job changes": func(w *watchedJobs, id string, breaks func()) {
			breaks()
			w.change(id)
		},
		"when the stream asks again": func(w *watchedJobs, id string, breaks func()) {
			w.set(func() { w.away[secretRepo] = true })
			w.change(id)
			time.Sleep(time.Second)
			breaks()
			w.set(func() { w.away[secretRepo] = false })
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatchedJobs(t)
				id := w.job(secretRepo, "changed")
				stream := w.watch("dev", nil)
				rename := func(from, to string) {
					if _, err := w.db.Pool().ExecContext(t.Context(), "ALTER TABLE "+from+" RENAME TO "+to); err != nil {
						t.Fatal(err)
					}
				}
				fails(w, id, func() { rename("jobs", "jobs_moved") })
				time.Sleep(watchKeepalive + time.Second)
				rename("jobs_moved", "jobs")
				time.Sleep(5 * time.Minute)
				select {
				case <-stream.ended:
					var last struct{ Error struct{ Code string } }
					if err := json.Unmarshal(stream.frames.last, &last); err != nil || last.Error.Code == "" {
						t.Errorf("the stream ends with %q, want an error", stream.frames.last)
					}
				default:
					if named(stream.close())[id] == 0 {
						t.Error("the stream goes on and never names the job, want its name or the end of the stream")
					}
				}
			})
		})
	}
}
