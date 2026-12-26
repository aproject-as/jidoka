package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
	"github.com/LeonBerner/tsune/internal/jobs/access"
	"github.com/LeonBerner/tsune/internal/jobs/record"
	"github.com/LeonBerner/tsune/internal/ship"
	"github.com/LeonBerner/tsune/internal/step/contract"
)

var errShippingStopped = errors.New("job is no longer shipping")

// guardedPull checks the job again right before each write to the forge.
type guardedPull struct {
	inner   forge.Pull
	store   shippingCheck
	job     record.Job
	stopped bool
	mayShip func(context.Context, record.Job) error
	refused error
}

func (g *guardedPull) Read(ctx context.Context) (forge.PullRequest, error) {
	if g.stopped {
		return forge.PullRequest{}, errShippingStopped
	}
	return g.inner.Read(ctx)
}

func (g *guardedPull) Checks(ctx context.Context) ([]forge.Check, error) {
	if g.stopped {
		return nil, errShippingStopped
	}
	return g.inner.Checks(ctx)
}

func (g *guardedPull) CheckOutput(ctx context.Context, check forge.Check) (forge.CheckOutput, error) {
	if g.stopped {
		return forge.CheckOutput{}, errShippingStopped
	}
	return g.inner.CheckOutput(ctx, check)
}

// RerunCheck changes no code, but it starts CI with Tsune's token, so it asks
// as a merge does.
func (g *guardedPull) RerunCheck(ctx context.Context, check forge.Check) error {
	if err := g.checkMayWrite(ctx); err != nil {
		return err
	}
	return g.inner.RerunCheck(ctx, check)
}

func (g *guardedPull) RequiredChecks(ctx context.Context) ([]forge.RequiredCheck, error) {
	if g.stopped {
		return nil, errShippingStopped
	}
	return g.inner.RequiredChecks(ctx)
}

func (g *guardedPull) UnmetRules(ctx context.Context, starter forge.Account) ([]string, error) {
	if g.stopped {
		return nil, errShippingStopped
	}
	return g.inner.UnmetRules(ctx, starter)
}

// In checkMayWrite, no answer from the forge is transient, so the next look
// asks again.
func (g *guardedPull) checkMayWrite(ctx context.Context) error {
	if err := g.checkStillShipping(ctx); err != nil {
		return err
	}
	err := g.mayShip(ctx, g.job)
	if err == nil {
		return nil
	}
	if !access.Permanent(err) {
		return forge.Classify(forge.Transient, err)
	}
	g.refused = err
	return forge.Classify(forge.Permanent, err)
}

func (g *guardedPull) checkStillShipping(ctx context.Context) error {
	ok, err := g.store.StillShipping(ctx, g.job)
	if err != nil {
		return err
	}
	if !ok {
		g.stopped = true
		return errShippingStopped
	}
	return nil
}

func (g *guardedPull) Merge(ctx context.Context, head string) (forge.MergeResult, error) {
	if err := g.checkMayWrite(ctx); err != nil {
		return forge.MergeResult{}, err
	}
	return g.inner.Merge(ctx, head)
}

// DeleteBranch only tidies up after a merge that Tsune sent, so it does not
// ask again whether the job may write.
func (g *guardedPull) DeleteBranch(ctx context.Context) error {
	if g.stopped {
		return errShippingStopped
	}
	return g.inner.DeleteBranch(ctx)
}

func (g *guardedPull) Name() string { return g.inner.Name() }

func (g *guardedPull) UpdateBranch(ctx context.Context) error {
	if err := g.checkMayWrite(ctx); err != nil {
		return err
	}
	return g.inner.UpdateBranch(ctx)
}

func (g *guardedPull) Diff(ctx context.Context) (string, error) {
	return g.inner.Diff(ctx)
}

func (g *guardedPull) Parents(ctx context.Context, sha string) ([]string, error) {
	return g.inner.Parents(ctx, sha)
}

func (g *guardedPull) OnBase(ctx context.Context, sha string) (bool, error) {
	return g.inner.OnBase(ctx, sha)
}

const (
	defaultPRInterval = time.Minute
	maxPRBackoff      = 5 * time.Minute
)

func (e *Engine) prInterval() time.Duration {
	if e.PRInterval <= 0 {
		return defaultPRInterval
	}
	return e.PRInterval
}

func (e *Engine) wait(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// checkPR finds the pull request by the branch Tsune named, never by asking
// the agent.
func (e *Engine) checkPR(ctx context.Context, listed record.Job) error {
	pr, err := e.lookUpPR(ctx, listed)
	if err != nil {
		return fmt.Errorf("job %s (%s): %w", listed.ID, listed.Repo, err)
	}
	if pr == nil {
		e.logLostEvalPR(listed)
		return nil
	}
	e.lostEvalPRs.Delete(listed.ID)
	if listed.Eval && !pr.Merged {
		if err := e.closeEvalPR(ctx, listed, *pr); err != nil {
			return fmt.Errorf("job %s (%s): close pull request #%d: %w", listed.ID, listed.Repo, pr.Number, err)
		}
		pr.Closed = true
	}
	if pr.Merged && mergeOfTheWatch(listed) {
		// The watch records a merge by the queue, or one with no answer, as
		// Tsune's own.
		if err := e.lookAt(ctx, listed, pr.Number); err != nil {
			return fmt.Errorf("job %s (%s): pull request #%d: %w", listed.ID, listed.Repo, pr.Number, err)
		}
		current, err := e.Store.Job(ctx, listed.ID)
		if err != nil {
			return fmt.Errorf("job %s (%s): %w", listed.ID, listed.Repo, err)
		}
		if current.State != jobs.PRReady {
			e.comments.forget(current.ID)
			return nil
		}
	}
	state := jobs.PROpen
	switch {
	case pr.Merged:
		state = jobs.PRMerged
	case pr.Closed:
		state = jobs.PRClosed
	}
	at := pr.ChangedAt
	if at.IsZero() {
		at = e.now()
	}
	update := record.PRUpdate{Number: pr.Number, State: state, At: at, OpenedAt: pr.OpenedAt}
	if state == jobs.PRMerged {
		reviews, err := e.humanReviews(ctx, listed.Repo, pr.Number, at)
		if err != nil {
			return fmt.Errorf("job %s (%s): reviews: %w", listed.ID, listed.Repo, err)
		}
		update.Reviews = &reviews
		if listed.MergeGateAt != nil {
			count, err := e.peopleCommits(ctx, listed.Repo, pr.Number, *listed.MergeGateAt)
			if err != nil {
				fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: cannot tell whether a person changed it after the merge gate: %v\n", listed.ID, pr.Number, err)
			} else {
				update.PeopleCommits = &count
			}
		}
	}
	if state == jobs.PRMerged && listed.SentMerge != nil && pr.Number == listed.PRNumber {
		if err := e.creditSentMerge(ctx, listed, pr.Number); err != nil {
			return fmt.Errorf("job %s (%s): pull request #%d: %w", listed.ID, listed.Repo, pr.Number, err)
		}
	}
	if state == jobs.PRMerged && listed.State != jobs.Cancelled {
		update.Triggers = e.resolveOnMerge(ctx, e.currentFactory(), listed, pr.MergeSHA)
	}
	job, same, err := e.Store.SetPRState(ctx, listed, update)
	if err != nil {
		return fmt.Errorf("job %s (%s): %w", listed.ID, listed.Repo, err)
	}
	if !same {
		// The job was cancelled or run again while GitHub was asked, so
		// what was asked about it is out of date.
		return nil
	}
	if state != jobs.PROpen {
		e.comments.forget(job.ID)
		fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d %s\n", job.ID, pr.Number, state)
		e.wakeAwaiting(ctx, job.ID)
		return nil
	}
	// A failed or cancelled job takes commands from its pull request, and
	// never gets shipping checks, auto-merge or PR Steward.
	if over, err := e.actOnComments(ctx, job, *pr); over || err != nil {
		if err != nil {
			return fmt.Errorf("job %s (%s): pull request #%d: %w", job.ID, listed.Repo, pr.Number, err)
		}
		return nil
	}
	if job.State == jobs.PRReady && job.Shipping != "" {
		if err := e.lookAt(ctx, job, pr.Number); err != nil {
			return fmt.Errorf("job %s (%s): pull request #%d: %w", job.ID, listed.Repo, pr.Number, err)
		}
	}
	return nil
}

// mergeOfTheWatch says whether the job's watch put its pull request in a merge
// queue, or sent a merge that got no answer.
func mergeOfTheWatch(job record.Job) bool {
	if job.State != jobs.PRReady || job.Shipping == "" {
		return false
	}
	var watch ship.Watch
	return json.Unmarshal([]byte(job.Shipping), &watch) == nil && (watch.Queued != "" || watch.MergeSent != "")
}

func (e *Engine) startWatch(ctx context.Context, job record.Job, request runnerv1.Ship) (string, error) {
	autoMerge, err := e.autoMerges(ctx, job)
	if err != nil {
		return "", err
	}
	// A Watch is strings, times and numbers, so it always encodes.
	body, _ := json.Marshal(ship.NewWatch(autoMerge, request, e.now()))
	return string(body), nil
}

func (e *Engine) lookAt(ctx context.Context, job record.Job, number int) error {
	forges := e.forges()
	if forges == nil || job.State != jobs.PRReady {
		return nil
	}
	host, repo, err := forges.Resolve(job.Repo)
	if err != nil {
		return err
	}
	var watch ship.Watch
	if err := json.Unmarshal([]byte(job.Shipping), &watch); err != nil {
		// What an older Tsune kept cannot be read, so leave the pull
		// request for a person rather than guess.
		fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: stopped waiting for checks: %v\n", job.ID, number, err)
		return e.setShipping(ctx, job, record.Shipped{})
	}
	watchForLook := watch
	if watchForLook.BaseBranch == "" && job.BaseBranch != "" {
		watchForLook.BaseBranch = job.BaseBranch
	}
	autoMerge, err := e.autoMerges(ctx, job)
	if err != nil {
		return err
	}
	autoMergeTurnedOff := !autoMerge && watchForLook.Hold == ""
	if autoMergeTurnedOff {
		// Every look asks again. So when a person turns a project's auto-merge
		// off, its in-flight pull requests do not merge. A failed check still
		// fails the job.
		watchForLook.Hold = "auto-merge is off"
	}
	var waitsFor *record.Job
	waited := false
	if watchForLook.Hold == "" {
		order, err := e.mergeOrder(ctx, job)
		if err != nil {
			return err
		}
		switch {
		case order.cannot != "":
			message := fmt.Sprintf("Left open: job %s, which started this job, %s, so it cannot merge first. %s",
				order.parent.ID, order.cannot, host.PRURL(repo, number))
			return e.setShipping(ctx, job, record.Shipped{Failed: true, At: e.now(), Message: message})
		case order.waits && job.AwaitsMerge == order.parent.ID:
			// The checks passed at the head that merges, so only the other
			// job's merge moves this one. Its merge wakes this workflow.
			return nil
		case order.waits:
			waitsFor = &order.parent
			watchForLook.Hold = "waits for job " + order.parent.ID + " to merge"
		default:
			waited = job.AwaitsMerge != ""
		}
	}
	heldHere := autoMergeTurnedOff || waitsFor != nil
	guarded := &guardedPull{inner: forge.PullOn(host, repo, number), store: e.Store, job: job, mayShip: e.mayShip}
	look, err := ship.LookOnce(ctx, guarded, watchForLook, e.now())
	if guarded.stopped || errors.Is(err, errShippingStopped) {
		return nil
	}
	if err != nil {
		// Keep a branch update's new head before the retry, so a later push
		// cannot be mistaken for Tsune's own branch update.
		if look.Outcome == ship.Waiting {
			if heldHere {
				look.Watch.Hold = watch.Hold
			}
			if body, marshalErr := json.Marshal(look.Watch); marshalErr == nil {
				_ = e.setShipping(ctx, job, record.Shipped{Shipping: string(body), At: e.now()})
			}
		}
		return err
	}
	if waitsFor != nil && look.Outcome == ship.LeftOpen && look.Message == "" {
		// Only the hold that the wait added leaves the pull request open with
		// no message, once its checks pass. The watch stays as it was.
		message := fmt.Sprintf("Checks passed. The merge waits for job %s, which started this job, to merge first.", waitsFor.ID)
		return e.setShipping(ctx, job, record.Shipped{Shipping: job.Shipping, Awaits: waitsFor.ID, At: e.now(), Message: message})
	}
	if heldHere {
		// The watch keeps its own hold, so auto-merge turned on again merges.
		look.Watch.Hold = watch.Hold
	}
	if look.Steward != nil {
		policy := e.retryPolicies(e.currentFactory(), job.Agent)[jobs.ChecksFailed]
		maxRetries := policy.Retries
		if maxRetries > 0 && job.Retried[jobs.ChecksFailed] < maxRetries {
			attempt := job.Retried[jobs.ChecksFailed] + 1
			printed := e.checkOutput(ctx, host, repo, number, job.ID, look.Steward)
			prompt := stewardPrompt(host.PRURL(repo, number), number, attempt, maxRetries, job.BaseBranch, look.Steward, printed)
			_, requeued, err := e.Store.StewardRequeue(ctx, job, record.StewardRequeueRequest{
				Retry:  policy,
				Prompt: prompt,
				Check:  fixingCheck(look),
			})
			if err != nil {
				return err
			}
			if requeued {
				fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: steward attempt %d/%d: %s; requeueing\n",
					job.ID, number, attempt, maxRetries, stewardLogReason(look.Steward))
				return nil
			}
			current, loadErr := e.Store.Job(ctx, job.ID)
			if loadErr != nil ||
				current.State != jobs.PRReady ||
				current.Shipping == "" ||
				!current.SamePRState(job) ||
				current.Retried[jobs.ChecksFailed] < maxRetries {
				return nil
			}
			job = current
		}
		if maxRetries > 0 && job.Retried[jobs.ChecksFailed] >= maxRetries {
			fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: steward retries exhausted (%d/%d): %s\n",
				job.ID, number, job.Retried[jobs.ChecksFailed], maxRetries, look.Log)
			look.Message = stewardExhaustedMessage(look.Message, job.Retried[jobs.ChecksFailed], maxRetries)
			look.Log = ""
		}
	}
	if look.Log != "" {
		fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: %s\n", job.ID, number, look.Log)
	}
	shipped := record.Shipped{Message: look.Message, At: e.now()}
	mergeSHA := ""
	switch look.Outcome {
	case ship.Settled:
		// A person merged or closed it, which the next look records.
		return nil
	case ship.Waiting:
		body, err := json.Marshal(look.Watch)
		if err != nil {
			return err
		}
		shipped.Shipping = string(body)
	case ship.LeftOpen:
		if guarded.refused != nil {
			// Tsune refused this one, not the forge.
			shipped.Message = "Left open: " + jobs.Sentence(guarded.refused.Error()) + " " + host.PRURL(repo, number)
		}
		if autoMergeTurnedOff && shipped.Message == "" {
			shipped.Message = "Left open: auto-merge is off. " + host.PRURL(repo, number)
		}
	case ship.Merged:
		shipped.Merged = true
		mergeSHA = look.MergeSHA
		if mergeSHA == "" && e.hasOnMerge(job) {
			if found, findErr := host.PRByNumber(ctx, repo, number); findErr == nil && found != nil && found.Merged {
				mergeSHA = found.MergeSHA
			}
		}
		if reviews, err := e.humanReviews(ctx, job.Repo, number, shipped.At); err != nil {
			fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: reviews: %v\n", job.ID, number, err)
		} else {
			shipped.Reviews = &reviews
		}
		shipped.Triggers = e.resolveOnMerge(ctx, e.currentFactory(), job, mergeSHA)
	case ship.CheckFailed:
		shipped.Failed = true
	}
	if waited {
		shipped.Message = strings.TrimSpace(fmt.Sprintf("Job %s merged first, so this merge goes on. %s", job.AwaitsMerge, shipped.Message))
	}
	if err := e.setShipping(ctx, job, shipped); err != nil {
		return err
	}
	if shipped.Merged || shipped.Failed {
		e.wakeAwaiting(ctx, job.ID)
	}
	return nil
}

func fixingCheck(look ship.Look) *jobs.FixingCheck {
	if look.Steward == nil || look.Steward.Reason != ship.StewardCheckFailed {
		return nil
	}
	// A Watch is strings, times and numbers, so it always encodes.
	watch, _ := json.Marshal(look.Watch)
	return &jobs.FixingCheck{Check: look.Steward.Check, Link: look.Steward.Link, Watch: string(watch)}
}

const checkOutputTimeout = 20 * time.Second

// A fix run goes out without what the check printed, so checkOutput only logs
// a failure.
func (e *Engine) checkOutput(ctx context.Context, host forge.Forge, repo forge.RepoRef, number int, jobID string, s *ship.Steward) string {
	if s.Reason != ship.StewardCheckFailed {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, checkOutputTimeout)
	defer cancel()
	output, err := host.CheckOutput(ctx, repo, number, forge.Check{Name: s.Check, Link: s.Link})
	if err != nil && !errors.Is(err, forge.ErrNoCheckOutput) {
		fmt.Fprintf(e.Log, "tsune: job %s: pull request #%d: read the output of check %q: %v\n", jobID, number, s.Check, err)
	}
	return ship.QuoteCheckOutput(output)
}

func (e *Engine) logLostEvalPR(job record.Job) {
	if !job.Eval || job.State != jobs.PRReady {
		return
	}
	if _, logged := e.lostEvalPRs.LoadOrStore(job.ID, true); !logged {
		fmt.Fprintf(e.Log, "tsune: job %s (%s): cannot close the pull request of this eval job, because none is on the branch %s\n", job.ID, job.Repo, job.Branch())
	}
}

func (e *Engine) closeEvalPR(ctx context.Context, job record.Job, pr forge.PR) error {
	host, repo, err := e.forges().Resolve(job.Repo)
	if err != nil {
		return err
	}
	if !pr.Closed {
		where := "the job page"
		if link := e.JobURL(job.ID); link != "" {
			where = "[the job page](" + link + ")"
		}
		note := fmt.Sprintf("Eval job `%s` replayed `%s` for eval `%s`. Tsune closes eval pull requests; the change is on %s.", job.ID, job.ReplayOf, job.FactorySnapshot, where)
		if err := host.Comment(ctx, repo, pr.Number, note); err != nil {
			return err
		}
	}
	return host.Close(ctx, repo, pr.Number)
}

// The forge can merge a pull request and lose its answer. A merge at the head
// that a person sent from Tsune is then still theirs.
func (e *Engine) creditSentMerge(ctx context.Context, job record.Job, number int) error {
	host, repo, err := e.forges().Resolve(job.Repo)
	if err != nil {
		return err
	}
	pr, err := forge.PullOn(host, repo, number).Read(ctx)
	if err != nil || pr.State != forge.PRMerged || pr.HeadSHA != job.SentMerge.Head {
		return err
	}
	sent := job.SentMerge
	_, err = e.Store.RecordMerge(ctx, job.ID, sent.By, sent.User, sent.Login, number, sent.Head)
	return err
}

// lookUpPR finds the pull request of a job, which merges the job's branch
// into its base. A branch can have pull requests into more than one base, and
// only the one into the job's base is the job's.
//
// A person can change the base of a pull request on the forge. So the pull
// request that the job recorded by its number stays the job's, whatever its
// base is now. Its head must still be the job's branch. Each run of a job uses
// the same branch. So an open pull request into the job's base comes before a
// recorded one that is not open. ship.OpenPR and ship.Merge go by the same rule.
func (e *Engine) lookUpPR(ctx context.Context, job record.Job) (*forge.PR, error) {
	host, repo, err := e.forges().Resolve(job.Repo)
	if err != nil {
		return nil, err
	}
	var recorded *forge.PR
	if job.PRNumber > 0 {
		recorded, err = host.PRByNumber(ctx, repo, job.PRNumber)
		if err != nil {
			return nil, err
		}
		if recorded != nil && recorded.Head != job.Branch() {
			recorded = nil
		}
		if recorded != nil && !recorded.Closed && !recorded.Merged {
			return recorded, nil
		}
	}
	found, err := host.FindPR(ctx, repo, job.Branch(), job.BaseBranch)
	if err != nil {
		return nil, err
	}
	if recorded != nil && (found == nil || found.Closed || found.Merged) {
		return recorded, nil
	}
	return found, nil
}

func (e *Engine) humanReviews(ctx context.Context, repository string, number int, until time.Time) (jobs.Reviews, error) {
	host, repo, err := e.forges().Resolve(repository)
	if err != nil {
		return jobs.Reviews{}, err
	}
	found, err := host.Reviews(ctx, repo, number)
	if err != nil {
		return jobs.Reviews{}, err
	}
	var reviews jobs.Reviews
	for _, review := range found {
		if review.Bot || (!until.IsZero() && review.SubmittedAt.After(until)) {
			continue
		}
		if reviews.First == nil || review.SubmittedAt.Before(*reviews.First) {
			at := review.SubmittedAt
			reviews.First = &at
		}
		reviews.Count++
	}
	return reviews, nil
}

// In peopleCommits, a commit by anyone but a bot or Tsune may be a person's.
// So when no other commit counts, such a commit is an error and not a guess.
func (e *Engine) peopleCommits(ctx context.Context, repository string, number int, since time.Time) (int, error) {
	host, repo, err := e.forges().Resolve(repository)
	if err != nil {
		return 0, err
	}
	commits, err := host.PullCommits(ctx, repo, number)
	if err != nil {
		return 0, err
	}
	may, tsune := e.mayStartMemo(ctx), e.currentConfig().handle
	count := 0
	var unknown []string
	for _, commit := range commits {
		switch {
		case !commit.At.After(since) || commit.Bot || commit.Login == tsune:
		case may(commit.Login):
			count++
		default:
			unknown = append(unknown, commit.SHA)
		}
	}
	if count == 0 && len(unknown) > 0 {
		return 0, fmt.Errorf("nobody who may start jobs made commit %s", strings.Join(unknown, ", "))
	}
	return count, nil
}

func stewardLogReason(s *ship.Steward) string {
	switch s.Reason {
	case ship.StewardMergeConflict:
		if s.Detail != "" {
			return "merge conflict (" + s.Detail + ")"
		}
		return "merge conflict"
	default:
		return s.Detail
	}
}

func stewardExhaustedMessage(message string, used, maxRetries int) string {
	note := fmt.Sprintf("PR Steward exhausted %d/%d retries", used, maxRetries)
	if message == "" {
		return note
	}
	return fmt.Sprintf("%s (%s)", message, note)
}

func stewardSummary(number, attempt, maxRetries int, baseBranch string, s *ship.Steward) string {
	target := "the base branch"
	if baseBranch != "" {
		target = baseBranch
	}
	switch s.Reason {
	case ship.StewardCheckFailed:
		if s.Link != "" {
			return fmt.Sprintf("PR Steward (attempt %d/%d): check %q failed (%s). Requeueing to merge %s and fix.", attempt, maxRetries, s.Check, s.Link, target)
		}
		return fmt.Sprintf("PR Steward (attempt %d/%d): check %q failed. Requeueing to merge %s and fix.", attempt, maxRetries, s.Check, target)
	case ship.StewardMergeConflict:
		if s.Detail != "" {
			return fmt.Sprintf("PR Steward (attempt %d/%d): merge conflict on pull request #%d (%s). Requeueing to merge %s and resolve conflicts.", attempt, maxRetries, number, s.Detail, target)
		}
		return fmt.Sprintf("PR Steward (attempt %d/%d): merge conflict on pull request #%d. Requeueing to merge %s and resolve conflicts.", attempt, maxRetries, number, target)
	default:
		return fmt.Sprintf("PR Steward (attempt %d/%d): %s. Requeueing to fix.", attempt, maxRetries, s.Detail)
	}
}

func stewardPrompt(fallbackURL string, number, attempt, maxRetries int, baseBranch string, s *ship.Steward, printed string) string {
	prURL := s.PRURL
	if prURL == "" {
		prURL = fallbackURL
	}
	baseRef := contract.BaseRef(baseBranch)
	mergeStep := fmt.Sprintf("1. Fetch the latest default branch (`git fetch origin`) and merge `%s` into this branch (prefer merging over rebasing published commits so the pipeline's non-force push stays fast-forward).\n", baseRef)
	if baseBranch != "" {
		mergeStep = fmt.Sprintf("1. Fetch the latest target base branch (`git fetch origin`) and merge `%s` into this branch (prefer merging over rebasing published commits so the pipeline's non-force push stays fast-forward).\n", baseRef)
	}
	var b strings.Builder
	b.WriteString(stewardSummary(number, attempt, maxRetries, baseBranch, s))
	b.WriteString("\n\n")
	switch s.Reason {
	case ship.StewardCheckFailed:
		if s.Link != "" {
			fmt.Fprintf(&b, "Pull request #%d (%s) failed CI check %q (%s).\n\n", number, prURL, s.Check, s.Link)
		} else {
			fmt.Fprintf(&b, "Pull request #%d (%s) failed CI check %q.\n\n", number, prURL, s.Check)
		}
		if printed != "" {
			b.WriteString(printed + "\n\n")
		}
		b.WriteString(causeSteps(s.Check, baseRef))
		b.WriteString("Follow these steps on this pull request branch to bring it back to green:\n")
		b.WriteString(mergeStep)
		b.WriteString("2. Resolve any merge conflicts cleanly without dropping either branch's intent.\n")
		fmt.Fprintf(&b, "3. Inspect and fix the failing check (%q), reproducing the failure locally.\n", s.Check)
		b.WriteString("4. Run the repository's tests, linter, and type checker locally and confirm they pass.\n")
		b.WriteString("5. Commit your fixes on this branch. Do not push, open a new pull request, or merge — the pipeline will push the updated branch and re-run review and merge-gate.")
	case ship.StewardMergeConflict:
		if baseBranch != "" {
			fmt.Fprintf(&b, "Pull request #%d (%s) has merge conflicts with base branch %q (%s).\n\n", number, prURL, baseBranch, s.Detail)
		} else {
			fmt.Fprintf(&b, "Pull request #%d (%s) has merge conflicts with the base branch (%s).\n\n", number, prURL, s.Detail)
		}
		b.WriteString("Follow these steps on this pull request branch to resolve the conflicts and bring it back to green:\n")
		b.WriteString(mergeStep)
		b.WriteString("2. Resolve all merge conflicts cleanly, preserving both the base branch changes and this pull request's intent.\n")
		b.WriteString("3. Run the repository's tests, linter, and type checker locally to catch any semantic conflicts or regressions.\n")
		b.WriteString("4. Commit the resolution on this branch. Do not push, open a new pull request, or merge — the pipeline will push the updated branch and re-run review and merge-gate.")
	default:
		fmt.Fprintf(&b, "Pull request #%d (%s) needs attention: %s.\n\n", number, prURL, s.Detail)
		fmt.Fprintf(&b, "Fetch `origin`, merge `%s`, fix the issue, run the repository's checks locally, and commit your fixes on this branch.", baseRef)
	}
	return b.String()
}

func causeSteps(check, baseRef string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Before you change any code, find out why check %q failed, and write `$TSUNE_DIR/%s` with one JSON object: "+
		"`{\"cause\": \"…\", \"evidence\": \"…\", \"paths\": [\"…\"]}`. `evidence` is one sentence that shows the cause, "+
		"and `paths` lists the files the failure is in, relative to the repository's root, when you can tell. The cause is one of:\n", check, contract.CheckCauseFile)
	b.WriteString("- `regression`: this pull request's change caused the failure. Go on with the steps below.\n")
	fmt.Fprintf(&b, "- `fails_on_base`: the check fails the same way on `%s`, without this change. Show it there before you say so.\n", baseRef)
	b.WriteString("- `flaky`: the check fails now and then whatever the change, such as a timeout or a race in a test this change does not touch. " +
		"A failure in a test file this pull request adds or edits is never flaky.\n")
	b.WriteString("- `unknown`: you cannot tell which of these it is.\n")
	b.WriteString("For any cause but `regression`, write the file and stop: change and commit nothing. Tsune runs a flaky check again itself, at the same commit, " +
		"and leaves the pull request for a person otherwise. A check run again must still pass before the pull request merges.\n\n")
	return b.String()
}

// A login that mayStartMemo cannot ask about counts for nothing.
func (e *Engine) mayStartMemo(ctx context.Context) func(string) bool {
	known := map[string]bool{}
	return func(login string) bool {
		if e.MayStartJobs == nil || login == e.Live.Settings().Handle {
			return false
		}
		may, ok := known[login]
		if !ok {
			var err error
			if may, err = e.MayStartJobs(ctx, login); err != nil {
				fmt.Fprintf(e.Log, "tsune: may %s start jobs: %v\n", login, err)
			}
			known[login] = may
		}
		return may
	}
}
