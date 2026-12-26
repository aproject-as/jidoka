package controlplane

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	eventsv1 "github.com/LeonBerner/tsune/api/events/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/internal/apicall"
	"github.com/LeonBerner/tsune/internal/jobs/record"
)

const (
	watchBatchInterval = 250 * time.Millisecond
	// A proxy or tunnel can close a response that sends nothing for a while.
	// Cloudflare does so after about two minutes.
	watchKeepalive     = 30 * time.Second
	defaultSendTimeout = 30 * time.Second
	watchEventPage     = 200
	// A forge that hangs can take 10 seconds for each repository, and the stream sends nothing meanwhile.
	watchAskTime = 10 * time.Second
)

type streamKey struct{}

type streamWriter struct {
	controller *http.ResponseController
	timeout    time.Duration
}

// The server's timeouts bound a unary call and would end a stream after two
// minutes. Each message gets its own write deadline instead (see send).
func outliveTimeouts(sendTimeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		_ = controller.SetReadDeadline(time.Time{})
		_ = controller.SetWriteDeadline(time.Time{})
		writer := streamWriter{controller: controller, timeout: sendTimeout}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), streamKey{}, writer)))
	})
}

// On HTTP/2 a deadline that passes resets the stream even while it sends
// nothing. So send clears the deadline after the write.
func send[Message any](ctx context.Context, stream interface{ Send(*Message) error }, message *Message) error {
	writer, ok := ctx.Value(streamKey{}).(streamWriter)
	if !ok {
		return stream.Send(message)
	}
	_ = writer.controller.SetWriteDeadline(time.Now().Add(writer.timeout))
	err := stream.Send(message)
	_ = writer.controller.SetWriteDeadline(time.Time{})
	return err
}

type watchStream[Message any] struct {
	ctx       context.Context
	stream    interface{ Send(*Message) error }
	heartbeat func() *Message
	closed    <-chan struct{}
	quiet     *time.Timer
	// askAgain can be nil. It runs at each watchKeepalive, also on a stream that is never quiet.
	askAgain func() error
}

func newWatchStream[Message any](ctx context.Context, f *feed, stream interface{ Send(*Message) error }, heartbeat func() *Message) *watchStream[Message] {
	return &watchStream[Message]{ctx: ctx, stream: stream, heartbeat: heartbeat, closed: f.closed, quiet: time.NewTimer(watchKeepalive)}
}

func (o *watchStream[Message]) send(message *Message) error {
	o.quiet.Reset(watchKeepalive)
	return send(o.ctx, o.stream, message)
}

func (o *watchStream[Message]) follow(w *watcher, onBatch func([]change) error) error {
	var again <-chan time.Time
	if o.askAgain != nil {
		ticker := time.NewTicker(watchKeepalive)
		defer ticker.Stop()
		again = ticker.C
	}
	pause := func(wake <-chan struct{}, timer <-chan time.Time) error {
		for {
			select {
			case <-o.ctx.Done():
				return o.ctx.Err()
			case <-o.closed:
				return connect.NewError(connect.CodeUnavailable, errors.New("tsune is shutting down"))
			case <-o.quiet.C:
				// A heartbeat keeps the stream open past a proxy's idle timeout, so the caller
				// must still be allowed to watch.
				if err := recheck(o.ctx); err != nil {
					return err
				}
				if err := o.send(o.heartbeat()); err != nil {
					return err
				}
			case <-again:
				if err := o.askAgain(); err != nil {
					return err
				}
			case <-wake:
				return nil
			case <-timer:
				return nil
			}
		}
	}
	for {
		if err := pause(w.wake, nil); err != nil {
			return err
		}
		batch := w.take()
		if len(batch) == 0 {
			continue
		}
		if err := recheck(o.ctx); err != nil {
			return err
		}
		if err := onBatch(batch); err != nil {
			return err
		}
		if err := pause(nil, time.After(watchBatchInterval)); err != nil {
			return err
		}
	}
}

func (a jobAPI) WatchJobs(ctx context.Context, _ *connect.Request[tsunev1.WatchJobsRequest], stream *connect.ServerStream[tsunev1.WatchJobsResponse]) error {
	// Subscribe before the first message, so a client that reads its jobs after
	// it misses no change.
	w, cancel := a.feed.watch("")
	defer cancel()
	out := newWatchStream(ctx, a.feed, stream, func() *tsunev1.WatchJobsResponse {
		return &tsunev1.WatchJobsResponse{Heartbeat: true}
	})
	if err := out.send(&tsunev1.WatchJobsResponse{}); err != nil {
		return err
	}
	// unanswered has the time of the last question about each job.
	unanswered := map[string]time.Time{}
	name := func(jobID string) error {
		// A job that is gone is named too, since nothing of it is left to hide.
		job, err := a.store.Job(ctx, jobID)
		if err != nil && !errors.Is(err, record.ErrNotFound) {
			return apicall.Error(err)
		}
		if err == nil {
			may, err := a.callers.MayRead(ctx, job.Repo)
			switch code := connect.CodeOf(err); {
			case err == nil && !may, code == connect.CodeNotFound:
				delete(unanswered, jobID)
				return nil
			case code == connect.CodeUnavailable:
				unanswered[jobID] = time.Now()
				return nil
			case err != nil:
				return err
			}
		}
		delete(unanswered, jobID)
		return out.send(&tsunev1.WatchJobsResponse{JobId: jobID})
	}
	out.askAgain = func() error {
		if len(unanswered) == 0 {
			return nil
		}
		if err := recheck(ctx); err != nil {
			return err
		}
		started := time.Now()
		longestFirst := slices.SortedFunc(maps.Keys(unanswered), func(a, b string) int {
			return cmp.Or(unanswered[a].Compare(unanswered[b]), strings.Compare(a, b))
		})
		for _, jobID := range longestFirst {
			if time.Since(started) >= watchAskTime {
				return nil
			}
			if err := name(jobID); err != nil {
				return err
			}
		}
		return nil
	}
	return out.follow(w, func(batch []change) error {
		named := map[string]bool{}
		for _, c := range batch {
			if c.output || named[c.job] {
				continue
			}
			named[c.job] = true
			if err := name(c.job); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a jobAPI) WatchJob(ctx context.Context, request *connect.Request[tsunev1.WatchJobRequest], stream *connect.ServerStream[tsunev1.WatchJobResponse]) error {
	jobID := request.Msg.JobId
	// Subscribe before reading anything. Then a change that commits after this
	// point is read below or wakes the loop.
	w, cancel := a.feed.watch(jobID)
	defer cancel()
	if _, err := a.callers.ReadableJob(ctx, jobID); err != nil {
		return err
	}
	last, err := a.store.LastEventSeq(ctx, jobID)
	if err != nil {
		return apicall.Error(err)
	}
	sent := last
	if request.Msg.SinceSeq != nil {
		if sent = *request.Msg.SinceSeq; sent < 0 || sent > last {
			return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("since_seq %d is not in the log of job %q, which ends at %d", sent, jobID, last))
		}
	}
	out := newWatchStream(ctx, a.feed, stream, func() *tsunev1.WatchJobResponse {
		return &tsunev1.WatchJobResponse{Seq: sent, Heartbeat: true}
	})
	if err := out.send(&tsunev1.WatchJobResponse{Seq: sent}); err != nil {
		return err
	}
	catchUp := func() error {
		for {
			records, err := a.store.EventsAfter(ctx, jobID, sent, watchEventPage)
			if err != nil {
				return apicall.Error(err)
			}
			for _, record := range records {
				if err := out.send(&tsunev1.WatchJobResponse{Seq: record.Seq, Event: jobEvent(record)}); err != nil {
					return err
				}
				sent = record.Seq
			}
			if len(records) < watchEventPage {
				return nil
			}
		}
	}
	if err := catchUp(); err != nil {
		return err
	}
	return out.follow(w, func(batch []change) error {
		if _, err := a.callers.ReadableJob(ctx, jobID); err != nil {
			return err
		}
		if err := catchUp(); err != nil {
			return err
		}
		runs := map[string]bool{}
		for _, c := range batch {
			if c.run != "" {
				if !runs[c.run] {
					runs[c.run] = true
					if err := out.send(&tsunev1.WatchJobResponse{Seq: sent, RunId: c.run}); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
}

func jobEvent(record eventsv1.Record) *tsunev1.JobEvent {
	return &tsunev1.JobEvent{
		Seq:     record.Seq,
		Type:    string(record.Type),
		Version: int32(record.Version),
		Actor:   record.Actor,
		At:      timestamppb.New(record.At),
		Body:    string(record.Body),
	}
}
