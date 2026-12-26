package controlplane

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/identity"
	"github.com/LeonBerner/tsune/internal/jobs/access"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

const (
	openRepo   = "owner/open"
	secretRepo = "owner/secret"
	otherRepo  = "owner/other"
)

type watchedJobs struct {
	t     *testing.T
	api   jobAPI
	db    *database.DB
	store *jobstore.Store

	mu     sync.Mutex
	people map[string]access.Person
	reads  map[string]bool
	away   map[string]bool
	asked  map[string]int
}

func (w *watchedJobs) ActsFor(_ context.Context, maker identity.Maker) (string, error) {
	return maker.UserID, nil
}

func (w *watchedJobs) Person(_ context.Context, id string) (access.Person, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	person, ok := w.people[id]
	if !ok {
		return access.Person{}, access.ErrNoPerson
	}
	return person, nil
}

func (w *watchedJobs) Holder(context.Context, string, string) (access.Person, error) {
	return access.Person{}, access.ErrNoPerson
}

func (w *watchedJobs) permission(_ context.Context, repo forge.RepoRef, account forge.Account) (forge.Permission, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked[repo.Path()]++
	switch {
	case w.away[repo.Path()]:
		return "", forge.Classify(forge.Transient, errors.New("bad gateway"))
	case w.reads[account.ID+" "+repo.Path()]:
		return forge.PermissionRead, nil
	}
	return forge.PermissionNone, nil
}

func (w *watchedJobs) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

func (w *watchedJobs) questions(repo string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.asked[repo]
}

func member(id string) access.Person {
	return access.Person{ID: id, Name: id, MayStartJobs: true, Accounts: map[string]forge.Account{forge.GitHubHost: {ID: id, Login: id}}}
}

func newWatchedJobs(t *testing.T) *watchedJobs {
	t.Helper()
	db := databasetest.OpenSQLite(t)
	w := &watchedJobs{
		t:      t,
		db:     db,
		store:  jobstore.New(db),
		people: map[string]access.Person{"dev": member("dev"), "obs": member("obs")},
		reads:  map[string]bool{"dev " + openRepo: true, "dev " + secretRepo: true, "dev " + otherRepo: true},
		away:   map[string]bool{},
		asked:  map[string]int{},
	}
	github := forgetest.New()
	github.PermissionFunc = w.permission
	checker := &access.Checker{People: w, Forges: func() forge.Forges { return forge.Forges{forge.GitHubHost: github} }, Now: time.Now}
	callers := apicall.Callers{People: w, Access: checker, Jobs: w.store, Runs: w.store}
	w.api = jobAPI{jobViews: jobViews{callers: callers, store: w.store}, feed: newFeed()}
	return w
}

func (w *watchedJobs) job(repo, key string) string {
	w.t.Helper()
	job, _, err := w.store.CreateJob(w.t.Context(), record.NewJob{Source: "api", Repo: repo, Title: key, Body: "Do the work", Agent: "default", CreatedBy: "dev", SourceKey: key})
	if err != nil {
		w.t.Fatal(err)
	}
	return job.ID
}

func (w *watchedJobs) change(id string) { w.api.feed.publish(change{job: id}) }

type heardFrames struct {
	client watchClient
	header http.Header
	body   bytes.Buffer
	last   []byte
}

func (f *heardFrames) Header() http.Header { return f.header }
func (f *heardFrames) WriteHeader(int)     {}
func (f *heardFrames) Flush()              {}

func (f *heardFrames) Write(written []byte) (int, error) {
	f.body.Write(written)
	for f.body.Len() >= 5 {
		frame := f.body.Bytes()
		end := 5 + int(binary.BigEndian.Uint32(frame[1:5]))
		if len(frame) < end {
			break
		}
		if frame[0] != 0 {
			f.last = bytes.Clone(frame[5:end])
		} else {
			var message tsunev1.WatchJobsResponse
			if err := proto.Unmarshal(frame[5:end], &message); err != nil {
				return 0, err
			}
			if err := f.client.Send(&message); err != nil {
				return 0, err
			}
		}
		f.body.Next(end)
	}
	return len(written), nil
}

type openWatch struct {
	t      *testing.T
	frames *heardFrames
	leave  context.CancelFunc
	ended  chan struct{}
}

func (w *watchedJobs) watch(person string, mayWatch func() error) *openWatch {
	w.t.Helper()
	ctx, leave := context.WithCancel(withPrincipal(w.t.Context(), Principal{Caller: apicall.Caller{UserID: person, Name: person}}))
	if mayWatch != nil {
		ctx = context.WithValue(ctx, recheckKey{}, mayWatch)
	}
	o := &openWatch{
		t:      w.t,
		frames: &heardFrames{client: watchClient{opened: time.Now(), heard: make(chan heard, 4096)}, header: http.Header{}},
		leave:  leave,
		ended:  make(chan struct{}),
	}
	request := httptest.NewRequestWithContext(ctx, http.MethodPost, tsunev1connect.JobServiceWatchJobsProcedure, bytes.NewReader(make([]byte, 5)))
	request.Header.Set("Content-Type", "application/connect+proto")
	go func() {
		defer close(o.ended)
		connect.NewServerStreamHandler(tsunev1connect.JobServiceWatchJobsProcedure, w.api.WatchJobs).ServeHTTP(o.frames, request)
	}()
	synctest.Wait()
	if got := o.heard(); len(got) != 1 || got[0] != (heard{}) {
		w.t.Fatalf("the stream starts with %v, want one empty message", got)
	}
	return o
}

func (o *openWatch) heard() []heard {
	synctest.Wait()
	var got []heard
	for {
		select {
		case message := <-o.frames.client.heard:
			got = append(got, message)
		default:
			return got
		}
	}
}

func (o *openWatch) close() []heard {
	got := o.heard()
	o.leave()
	<-o.ended
	return got
}

func named(messages []heard) map[string]int {
	times := map[string]int{}
	for _, message := range messages {
		if !message.heartbeat {
			times[message.jobID]++
		}
	}
	return times
}

func requireNamed(t *testing.T, when string, messages []heard, want map[string]int) {
	t.Helper()
	if got := named(messages); !maps.Equal(got, want) {
		t.Fatalf("%s the stream names %v, want %v", when, got, want)
	}
}

func TestAWatchNamesALeftOutJobOnceTheForgeAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		id := w.job(secretRepo, "left-out")
		w.set(func() { w.away[secretRepo] = true })
		stream := w.watch("dev", nil)
		time.Sleep(10 * time.Second)
		w.change(id)

		time.Sleep(10 * time.Minute)
		away := stream.heard()
		requireNamed(t, "while the forge is away", away, map[string]int{})
		last := time.Duration(0)
		for _, message := range away {
			if message.at-last > watchKeepalive+time.Second {
				t.Fatalf("the stream is silent from %v to %v", last, message.at)
			}
			last = message.at
		}
		if len(away) > 25 {
			t.Errorf("in 10 minutes the stream sends %d messages, want only its heartbeats", len(away))
		}
		if asked := w.questions(secretRepo); asked > 25 {
			t.Errorf("in 10 minutes the stream asks the forge %d times, want at most once for each heartbeat", asked)
		}

		w.set(func() { w.away[secretRepo] = false })
		time.Sleep(watchKeepalive + time.Second)
		requireNamed(t, "once the forge answers", stream.heard(), map[string]int{id: 1})
		asked := w.questions(secretRepo)
		time.Sleep(10 * time.Minute)
		requireNamed(t, "after that", stream.close(), map[string]int{})
		if again := w.questions(secretRepo); again != asked {
			t.Errorf("the stream asks the forge %d times more about a job that it named", again-asked)
		}
	})
}

func TestAWatchForgetsALeftOutJobThatThePersonMayNotRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		id := w.job(secretRepo, "left-out")
		w.set(func() { w.away[secretRepo] = true })
		stream := w.watch("dev", nil)
		w.change(id)
		time.Sleep(5 * time.Minute)

		w.set(func() { w.away[secretRepo], w.reads["dev "+secretRepo] = false, false })
		time.Sleep(2 * time.Minute)
		asked := w.questions(secretRepo)
		if asked < 2 {
			t.Fatalf("the stream asked the forge %d times, want it to ask again", asked)
		}
		w.set(func() { w.reads["dev "+secretRepo] = true })
		time.Sleep(5 * time.Minute)
		requireNamed(t, "after the forge said no", stream.close(), map[string]int{})
		if again := w.questions(secretRepo); again != asked {
			t.Errorf("the stream asks the forge %d times more after a no", again-asked)
		}
	})
}

func TestAWatchAsksForItsOwnPersonAsTheyAreNow(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*watchedJobs)
		named  bool
	}{
		"nothing changed":               {func(*watchedJobs) {}, true},
		"they left the team":            {func(w *watchedJobs) { delete(w.people, "dev") }, false},
		"they have no account there":    {func(w *watchedJobs) { w.people["dev"] = access.Person{ID: "dev", MayStartJobs: true} }, false},
		"they have another account":     {func(w *watchedJobs) { w.people["dev"] = member("obs") }, false},
		"they are an admin since then":  {func(w *watchedJobs) { w.people["dev"] = access.Person{ID: "dev", Admin: true} }, true},
		"their account lost its access": {func(w *watchedJobs) { delete(w.reads, "dev "+secretRepo) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatchedJobs(t)
				id := w.job(secretRepo, "left-out")
				w.set(func() { w.away[secretRepo] = true })
				theirs, others := w.watch("dev", nil), w.watch("obs", nil)
				w.change(id)
				time.Sleep(45 * time.Second)
				w.set(func() {
					test.change(w)
					w.away[secretRepo] = false
				})
				time.Sleep(2 * time.Minute)
				want := map[string]int{}
				if test.named {
					want[id] = 1
				}
				requireNamed(t, "for the person", theirs.close(), want)
				requireNamed(t, "for a person who may not read the job", others.close(), map[string]int{})
			})
		})
	}
}

func TestAWatchThatIsNeverQuietStillNamesALeftOutJob(t *testing.T) {
	for _, pause := range []time.Duration{100 * time.Millisecond, time.Second, 20 * time.Second} {
		t.Run("a change every "+pause.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatchedJobs(t)
				id, busy := w.job(secretRepo, "left-out"), w.job(openRepo, "busy")
				w.set(func() { w.away[secretRepo] = true })
				stream := w.watch("dev", nil)
				w.change(id)
				keepBusy := func(length time.Duration) []heard {
					for end := time.Now().Add(length); time.Now().Before(end); time.Sleep(pause) {
						w.change(busy)
					}
					return stream.heard()
				}
				if times := named(keepBusy(5 * time.Minute)); times[id] != 0 || times[busy] == 0 {
					t.Fatalf("while the forge is away the stream names %v, want only the other job", times)
				}
				w.set(func() { w.away[secretRepo] = false })
				if times := named(keepBusy(time.Minute)); times[id] != 1 {
					t.Errorf("in the minute after the forge answers the stream names %v, want the job that it left out once", times)
				}
				stream.close()
			})
		})
	}
}

func TestAWatchNamesALeftOutJobThatChangesAgainOnce(t *testing.T) {
	for name, change := range map[string]func(w *watchedJobs, id string){
		"while the forge is away": func(w *watchedJobs, id string) {
			for range 5 {
				w.change(id)
				time.Sleep(20 * time.Second)
			}
			w.set(func() { w.away[secretRepo] = false })
		},
		"when the forge answers": func(w *watchedJobs, id string) {
			w.set(func() { w.away[secretRepo] = false })
			w.change(id)
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatchedJobs(t)
				id := w.job(secretRepo, "left-out")
				w.set(func() { w.away[secretRepo] = true })
				stream := w.watch("dev", nil)
				w.change(id)
				time.Sleep(47 * time.Second)
				change(w, id)
				time.Sleep(5 * time.Minute)
				requireNamed(t, "in all", stream.close(), map[string]int{id: 1})
			})
		})
	}
}

func TestAWatchNamesEachLeftOutJobWhenItsForgeAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		one, two, other := w.job(secretRepo, "one"), w.job(secretRepo, "two"), w.job(otherRepo, "other")
		w.set(func() { w.away[secretRepo], w.away[otherRepo] = true, true })
		stream := w.watch("dev", nil)
		for _, id := range []string{one, two, other} {
			w.change(id)
			time.Sleep(time.Second)
		}
		time.Sleep(time.Minute)
		w.set(func() { w.away[secretRepo] = false })
		time.Sleep(watchKeepalive + time.Second)
		requireNamed(t, "when one repository has an answer", stream.heard(), map[string]int{one: 1, two: 1})
		w.set(func() { w.away[otherRepo] = false })
		time.Sleep(watchKeepalive + time.Second)
		requireNamed(t, "when the other one has an answer too", stream.close(), map[string]int{other: 1})
	})
}

func TestAWatchNamesALeftOutJobThatIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		id := w.job(secretRepo, "left-out")
		w.set(func() { w.away[secretRepo] = true })
		stream := w.watch("dev", nil)
		w.change(id)
		time.Sleep(time.Minute)
		if _, err := w.store.Cancel(t.Context(), id, "dev"); err != nil {
			t.Fatal(err)
		}
		if err := w.store.DeleteJob(t.Context(), id); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Minute)
		requireNamed(t, "after the job is gone", stream.close(), map[string]int{id: 1})
	})
}

func TestAWatchNamesNoLeftOutJobOnceItsCallerMayNotWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		id, readable := w.job(secretRepo, "left-out"), w.job(openRepo, "readable")
		var revoked bool
		w.set(func() { w.away[secretRepo] = true })
		stream := w.watch("dev", func() error {
			w.mu.Lock()
			defer w.mu.Unlock()
			if revoked {
				return connect.NewError(connect.CodeUnauthenticated, errors.New("the token is revoked"))
			}
			return nil
		})
		w.change(id)
		time.Sleep(40 * time.Second)
		w.change(readable)
		time.Sleep(5 * time.Second)
		w.set(func() { revoked, w.away[secretRepo] = true, false })
		time.Sleep(time.Minute)
		select {
		case <-stream.ended:
		default:
			t.Error("the stream outlives the access of its caller")
		}
		requireNamed(t, "in all", stream.close(), map[string]int{readable: 1})
	})
}

func TestAWatchNamesAJobAtOnceWhenTheForgeAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		readable, hidden := w.job(openRepo, "readable"), w.job("owner/hidden", "hidden")
		stream := w.watch("dev", nil)
		w.change(readable)
		w.change(hidden)
		w.change(readable)
		time.Sleep(time.Second)
		got := stream.heard()
		requireNamed(t, "within a second", got, map[string]int{readable: 1})
		if !slices.ContainsFunc(got, func(h heard) bool { return h.jobID == readable && h.at < time.Second }) {
			t.Errorf("the client heard %v, want the job at once", got)
		}
		time.Sleep(5 * time.Minute)
		requireNamed(t, "after that", stream.close(), map[string]int{})
	})
}
