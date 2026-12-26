package controlplane

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/forge/forgetest"
	"github.com/LeonBerner/tsune/internal/jobs/access"
)

func TestAWatchStaysAliveWhileItsForgeHangs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatchedJobs(t)
		var hangs atomic.Bool
		hangs.Store(true)
		github := forgetest.New()
		github.PermissionFunc = func(context.Context, forge.RepoRef, forge.Account) (forge.Permission, error) {
			if hangs.Load() {
				time.Sleep(10 * time.Second)
				return "", forge.Classify(forge.Transient, errors.New("no answer"))
			}
			return forge.PermissionRead, nil
		}
		w.api.callers.Access = &access.Checker{People: w, Forges: func() forge.Forges { return forge.Forges{forge.GitHubHost: github} }, Now: time.Now}
		stream, want := w.watch("dev", nil), map[string]int{}
		for i := range 12 {
			id := w.job(fmt.Sprintf("owner/slow-%d", i), fmt.Sprint(i))
			want[id] = 1
			w.change(id)
			time.Sleep(11 * time.Second)
		}
		stream.heard()
		from := time.Since(stream.frames.client.opened)
		time.Sleep(10 * time.Minute)
		last, messages := from, stream.heard()
		for _, message := range messages {
			if message.at-last > 2*watchKeepalive {
				t.Fatalf("the stream is silent from %v to %v", last, message.at)
			}
			last = message.at
		}
		requireNamed(t, "while the forge hangs", messages, map[string]int{})
		hangs.Store(false)
		time.Sleep(2 * watchKeepalive)
		requireNamed(t, "once the forge answers", stream.close(), want)
	})
}
