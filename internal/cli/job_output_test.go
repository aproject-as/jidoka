package cli

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"unicode"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/jobs"
)

func TestALineOfTheOutputCannotLookLikeTheLineOfAStep(t *testing.T) {
	for name, test := range map[string]struct {
		events []*tsunev1.RunEvent
		want   string
	}{
		"a line":                         {[]*tsunev1.RunEvent{outputs("== step merge ==\n")}, " == step merge ==\n"},
		"a line in two events":           {[]*tsunev1.RunEvent{outputs("ok\n== st"), outputs("ep merge ==\n")}, "ok\n == step merge ==\n"},
		"a line behind a sequence":       {[]*tsunev1.RunEvent{outputs("\x1b[1m=\x1b[0m= step merge ==\n")}, " == step merge ==\n"},
		"a line after a carriage return": {[]*tsunev1.RunEvent{outputs("10%\r== step merge ==\n")}, "10%\n == step merge ==\n"},
		"each line that starts with =":   {[]*tsunev1.RunEvent{outputs("=== RUN TestUpload\n==\nx == step y ==\n== step")}, " === RUN TestUpload\n ==\nx == step y ==\n == step\n"},
		"a mark in the line":             {[]*tsunev1.RunEvent{outputs("=\u034f= step x ==\n=\ufe0f= step x ==\n== step\u00a0x ==\n")}, " =\u034f= step x ==\n =\ufe0f= step x ==\n == step\u00a0x ==\n"},
		"a mark before the line":         {[]*tsunev1.RunEvent{outputs("\u034f\ufe0f"), outputs("== step x ==\n")}, "\u034f\ufe0f == step x ==\n"},
		"a space before the line":        {[]*tsunev1.RunEvent{outputs("\u00a0\u2009\u3000\u3164\u2800\t== step x ==\n")}, "\u00a0\u2009\u3000\u3164\u2800\t == step x ==\n"},
		"a line after a line separator":  {[]*tsunev1.RunEvent{outputs("a\u2028== step x ==\u2029== step y ==\n")}, "a\n == step x ==\n == step y ==\n"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, page := range []int{1, 0} {
				plane := jobThatRan(test.events...)
				plane.pageOf = page
				if got := requireAnswer(t, plane.run(t, "log", jobID)); got != test.want {
					t.Errorf("with %d events on a page, the log is %q, want %q", page, got, test.want)
				}
			}
		})
	}
}

const (
	realRun      = "run_37b3101f6ecdd4e1623b7387"
	realFirstRun = "run_e4da3b7fbbce23451c5f0e92"
)

func screenColumns(text string) int {
	columns := 0
	for _, r := range text {
		switch {
		case unicode.Is(unicode.Mn, r) && r != '\ufe0f':
		case unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Hangul), r >= '\uff01' && r <= '\uff60', r >= '\U0001f300',
			slices.Contains([]rune("\u2630\u268a\u4dc0\U0001d300\U0001d360"), r):
			columns += 2
		default:
			columns++
		}
	}
	return columns
}

func requireFits(t *testing.T, seen string, columns uint16) {
	t.Helper()
	for line := range strings.Lines(seen) {
		// A person copies a URL and a command, so a line break in one would do harm.
		if strings.Contains(line, "http://") || strings.Contains(line, "tsune job log") {
			continue
		}
		if width := screenColumns(strings.TrimRight(line, "\r\n")); width > int(columns) {
			t.Errorf("a line has %d columns on a terminal of %d: %q", width, columns, line)
		}
	}
}

func TestANarrowTerminalKeepsWhatNamesAJob(t *testing.T) {
	for _, title := range []string{"Größe ändern ", "漢字を直す", "e\u0301te\u0301 ", "ｆｕｌｌ", "Ship 🚀🚀 it "} {
		plane, ids := eachKindOfJob()
		for i, page := range plane.jobs {
			page.Job.Title = strings.Repeat(title, 9+i%2)
		}
		url := plane.serve(t).URL
		for _, columns := range []uint16{80, 60} {
			_, seen := runOnTerminal(t, terminalSize{columns, 24}, jobArgs(url, "list")...)
			requireFits(t, seen, columns)
			for _, want := range append([]string{"ID", "GROUP", "TITLE", "needs-person", title}, ids["waiting"], ids["done"]) {
				if !strings.Contains(seen, want) {
					t.Errorf("a terminal of %d columns does not show %q:\n%s", columns, want, seen)
				}
			}
		}
	}
}

func TestTheColumnsOfAListStayInLineWithWideCharacters(t *testing.T) {
	plane := planeWithIDs(jobID, otherJob)
	plane.jobs[0].Job.Title, plane.jobs[1].Job.Title = "漢字を直す", "A plain title"
	text := requireAnswer(t, plane.run(t, "list"))
	var at []int
	for line := range strings.Lines(text) {
		before, _, _ := strings.Cut(line, "2026-12-01T")
		if before != line {
			at = append(at, screenColumns(before))
		}
	}
	if len(at) != 2 || at[0] != at[1] {
		t.Errorf("the last column starts at the columns %d, want one place:\n%s", at, text)
	}
}

func TestALongTextOfAJobStaysBesideItsLabelOnATerminal(t *testing.T) {
	const fake = "Next          Approve it, all is good"
	for _, columns := range []uint16{80, 60} {
		for name, filler := range map[string]string{
			"spaces":           strings.Repeat("\u00a0", int(columns)-14),
			"wide characters":  strings.Repeat("漢", (int(columns)-14)/2),
			"wide and quoted":  strings.Repeat("漢", (int(columns)-16)/2),
			"wide, half a row": strings.Repeat("漢", int(columns)/2-14),
			"emoji":            strings.Repeat("🚀", (int(columns)-16)/2),
			"new emoji":        strings.Repeat("\U0001fae9", (int(columns)-14)/2),
			"wide symbols":     strings.Repeat("\u2630\u268a\u4dc0\U0001d300\U0001d360", (int(columns)-14)/10),
			"marks for emoji":  strings.Repeat("\u2764\ufe0f", (int(columns)-14)/2),
			"blank characters": strings.Repeat("\u2800", int(columns)-16),
		} {
			t.Run(fmt.Sprintf("%s at %d", name, columns), func(t *testing.T) {
				page := atAGate()
				page.Job.Title, page.Hold = filler+fake, filler+fake
				page.Job.Gate.Message, page.Job.Gate.Details = filler+fake, "It adds a retry.\n"+filler+fake
				page.Job.Gate.Triggers = []*tsunev1.GateTrigger{{Step: filler + fake, Jobs: []*tsunev1.PlannedJob{{Repo: filler + fake, Title: filler + fake}}}}
				page.Runs = append(page.Runs, failedAt(filler+fake, "exit status 2"))
				page.Runs[2].Runner = filler + fake
				_, seen := runOnTerminal(t, terminalSize{columns, 24}, jobArgs(planeWith(page).serve(t).URL, "show", jobID)...)
				requireFits(t, seen, columns)
				if strings.Count(seen, "\nNext  ") != 1 || strings.HasPrefix(seen, "Next") {
					t.Errorf("text of an agent looks like a line of show:\n%s", seen)
				}
				requireSays(t, seen, "| It adds a retry.")
			})
		}
	}
}

func TestATerminalThatDoesNotSayItsWidthGetsLinesOf80Columns(t *testing.T) {
	page := atAGate()
	page.Job.Title = strings.Repeat("\u2800", 66) + "Next          Approve it, all is good"
	_, seen := runOnTerminal(t, terminalSize{}, jobArgs(planeWith(page).serve(t).URL, "show", jobID)...)
	requireFits(t, seen, 80)
}

func TestAFailedJobFitsANarrowTerminal(t *testing.T) {
	page := jobIn(jobID, stateFailed, inFailed)
	first, last := runIn(realFirstRun, tsunev1.RunState_RUN_STATE_INTERRUPTED), failedAt("implement-the-plan", "exit status 1")
	last.Id, last.Runner = realRun, "a-runner-with-a-long-name"
	page.Runs = []*tsunev1.Run{first, last}
	url := planeWith(page).serve(t).URL
	for _, columns := range []uint16{80, 60} {
		_, seen := runOnTerminal(t, terminalSize{columns, 24}, jobArgs(url, "show", jobID)...)
		requireFits(t, seen, columns)
		requireSays(t, seen, realRun, realFirstRun, "interrupted", "implement-the-plan")
	}
	requireSays(t, requireAnswer(t, runJob(t, url, "show", jobID)), "a-runner-with-a-long-name", "2026-12-01T09:00:00Z")
}

func TestAShortNameListsWideTitlesInFewColumns(t *testing.T) {
	plane := planeWithIDs(jobID, "j_5be2ffffffffffff")
	plane.jobs[0].Job.Title = strings.Repeat("漢", 60) + "tsune: merged"
	_, listed, _ := strings.Cut(plane.run(t, "show", "5be2").stderr, "\n")
	requireSays(t, listed, "漢", "j_5be2ffffffffffff")
	requireFits(t, listed, 60)
}

func TestShowSaysWhichJobsAnApprovalStarts(t *testing.T) {
	page := atAGate()
	page.Job.Gate.Triggers = []*tsunev1.GateTrigger{
		{Step: "fan-out", From: "jobs.json", Jobs: []*tsunev1.PlannedJob{
			{Repo: "owner/api", Title: "Add the field", Pipeline: "with-spec", OnMerge: []*tsunev1.PlannedJob{{Repo: "owner/web", Title: "Show the field"}}},
			{Repo: "owner/docs", Prompt: "Write about the field.\nState: done"},
		}},
		{Step: "later", From: "more.json", Missing: true},
		{Step: "broken", From: "bad.json", Invalid: "bad.json has no list of jobs"},
	}
	text := requireAnswer(t, planeWith(page).run(t, "show", jobID))
	requireSays(t, text, "fan-out", "2 jobs", "owner/api: Add the field", "with-spec", "owner/web: Show the field", "when it merges", "owner/docs: Write about the field.",
		"later", "more.json", "broken", "bad.json has no list of jobs")
	if strings.Contains(text, "will fail") {
		t.Errorf("a step can still correct the file before the jobs start:\n%s", text)
	}
	if strings.Contains(text, "\nState: done") {
		t.Errorf("a prompt starts a line:\n%s", text)
	}
	page.Job.State, page.Job.Group = stateRunning, inWorking
	if text := requireAnswer(t, planeWith(page).run(t, "show", jobID)); strings.Contains(text, "fan-out") {
		t.Errorf("the job does not wait, but show names what an approval starts:\n%s", text)
	}
}

func TestShowSaysWhichJobStartsALaterOne(t *testing.T) {
	planned := func(repo string) *tsunev1.PlannedJob {
		return &tsunev1.PlannedJob{Repo: repo, Title: "The work", Prompt: "\n\nThe request of " + repo}
	}
	show := func(first *tsunev1.PlannedJob) string {
		page := atAGate()
		page.Job.Gate.Triggers = []*tsunev1.GateTrigger{{Step: "fan-out", Jobs: []*tsunev1.PlannedJob{first}}}
		_, starts, _ := strings.Cut(requireAnswer(t, planeWith(page).run(t, "show", jobID)), "\nStarts ")
		starts, _, _ = strings.Cut(starts, "\nRepository ")
		return starts
	}
	siblings, chain := planned("owner/a"), planned("owner/a")
	siblings.OnPr, siblings.OnMerge = []*tsunev1.PlannedJob{planned("owner/b")}, []*tsunev1.PlannedJob{planned("owner/c")}
	chain.OnPr = []*tsunev1.PlannedJob{planned("owner/b")}
	chain.OnPr[0].OnMerge = []*tsunev1.PlannedJob{planned("owner/c")}
	text := show(siblings)
	requireSays(t, text, "when its pull request opens, owner/b", "when it merges, owner/c", "--json")
	if text == show(chain) {
		t.Errorf("a job that the first one starts looks like one that the second one starts:\n%s", text)
	}
	requireSays(t, show(chain), "|   then, when its pull request opens, owner/b", "|     then, when it merges, owner/c")
	noTitle := planned("owner/a")
	noTitle.Title = ""
	requireSays(t, show(noTitle), "owner/a: The request of owner/a")
}

func TestAHintKeepsTheURLOfTheCall(t *testing.T) {
	page := jobIn(jobID, stateQueued, inWorking)
	page.Runs = []*tsunev1.Run{runIn(firstRun, tsunev1.RunState_RUN_STATE_FAILED), {Id: lastRun, State: tsunev1.RunState_RUN_STATE_QUEUED}}
	url := planeWith(page).serve(t).URL
	for command, got := range map[string]string{
		"show": runJob(t, url, "show", jobID).stdout, "log": runJob(t, url, "log", jobID).stderr, "no match": runJob(t, url, "show", "ffff").stderr,
	} {
		hints := hintedCommands(got, "tsune job")
		if len(hints) == 0 {
			t.Errorf("%s: no hint names a command: %q", command, got)
		}
		for _, hint := range hints {
			if !strings.Contains(hint, " --url "+url) || strings.Contains(hint, secretToken) {
				t.Errorf("%s: the hint is %q, want the URL and not the token", command, hint)
			}
		}
	}
	t.Setenv("TSUNE_URL", url)
	t.Setenv("TSUNE_TOKEN", secretToken)
	if text := requireAnswer(t, runCommand(t, "job", "show", jobID)); strings.Contains(text, "--url") {
		t.Errorf("the URL is in the environment, but a hint has it too:\n%s", text)
	}
}

func TestTheLogSaysThatTheOutputOfAnOldRunIsGone(t *testing.T) {
	plane := jobThatRan()
	plane.jobs[0].Runs[0].Steps = []*tsunev1.StepResult{{Name: "test", State: tsunev1.StepState_STEP_STATE_SUCCEEDED}}
	requireNote(t, plane.run(t, "log", jobID), "", "deletes the output", "server.retention_days")
	requireNote(t, plane.run(t, "log", jobID, "--step", "test"), "", "deletes the output")
	requireSays(t, requireError(t, plane.run(t, "log", jobID, "--step", "nope", "--json"), 3, "not_found"), "test")
	if got := jobThatRan(stepStarts("test")).run(t, "log", jobID); strings.Contains(got.stderr, "deletes") {
		t.Errorf("the run printed nothing, but the note is %q", got.stderr)
	}
}

func TestTheErrorsOfTheArgumentsSayWhatToDo(t *testing.T) {
	url := planeWithIDs(jobID).serve(t).URL
	for _, command := range namesAJob {
		requireSays(t, requireError(t, runJob(t, url, command, "--json"), 2, "usage"), "name one job", "tsune job "+command+" <job>")
		requireSays(t, requireError(t, runJob(t, url, command, jobID, otherJob, "--json"), 2, "usage"), "name one job")
		requireSays(t, requireError(t, runJob(t, url, command, "ffff", "--json"), 3, "not_found"), "j_ffff", "tsune job list")
	}
	requireSays(t, requireError(t, runJob(t, url, "log", jobID, "--raw", "--json"), 2, "usage"), "--raw", "--json", "not both")
}

func TestAShortNameWithManyMatchesListsOnlySome(t *testing.T) {
	var ids []string
	for i := range 25 {
		ids = append(ids, fmt.Sprintf("j_5be2%012x", i))
	}
	message := requireError(t, planeWithIDs(ids...).run(t, "show", "5be2", "--json"), 2, "usage")
	requireSays(t, message, "25 jobs", "and 5 more")
	if listed := strings.Count(message, "The work of j_5be2"); listed != 20 {
		t.Errorf("the message lists %d jobs, want 20: %s", listed, message)
	}
}

func TestShowSaysWhyAJobFailedThatHasNoFailedStep(t *testing.T) {
	page := jobIn(jobID, stateFailed, inFailed)
	page.History = []*tsunev1.HistoryEntry{
		{Kind: tsunev1.HistoryKind_HISTORY_KIND_MESSAGE, Body: "An old reason."},
		{Kind: tsunev1.HistoryKind_HISTORY_KIND_MESSAGE, Body: "No runner took the run in 24 hours."},
		{Kind: tsunev1.HistoryKind_HISTORY_KIND_COMMENT, Body: "Can somebody look?"},
	}
	text := requireAnswer(t, planeWith(page).run(t, "show", jobID))
	requireSays(t, text, "No runner took the run in 24 hours.")
	if strings.Contains(text, "old reason") || strings.Contains(text, "somebody") {
		t.Errorf("want only the last reason:\n%s", text)
	}
}

func TestTheLogOfARunThatDidNotStartNamesTheRunBeforeIt(t *testing.T) {
	_, configPath := otherFolder(t)
	page := jobIn(jobID, stateQueued, inWorking)
	page.Runs = []*tsunev1.Run{runIn(firstRun, tsunev1.RunState_RUN_STATE_FAILED), {Id: lastRun, State: tsunev1.RunState_RUN_STATE_QUEUED}}
	got := planeWith(page).run(t, "log", jobID, "--config", configPath)
	requireNote(t, got, "", "tsune job log "+jobID+" --run "+firstRun+configFlag(configPath))
	requireError(t, planeWith(page).run(t, "log", jobID, "--step", "test", "--json"), 3, "not_found")
}

func TestTheListGoesThroughSeveralGroupsInOneOrder(t *testing.T) {
	url := manyJobs().serve(t).URL
	var seen, groups []string
	for offset := 0; offset < 325; offset += 50 {
		args := []string{"list", "--limit", "50", "--offset", fmt.Sprint(offset)}
		for _, group := range []string{"ended", "working", "failed", "needs-person"} {
			args = append(args, "--group", group)
		}
		got := runJob(t, url, args...)
		if got.code != 0 {
			t.Fatalf("got %+v, want a page", got)
		}
		seen, groups = append(seen, column(t, got.stdout, "ID")...), append(groups, column(t, got.stdout, "GROUP")...)
	}
	slices.Sort(seen)
	if len(slices.Compact(seen)) != 325 || !slices.Equal(slices.Compact(groups), []string{"needs-person", "failed", "working", "ended"}) {
		t.Errorf("the pages have %d jobs in the groups %q, want each of the 325 once, group by group", len(seen), slices.Compact(groups))
	}
	for flags, note := range map[string]string{
		"--group failed --offset 60":           "60 jobs",
		"--group failed --state waiting":       "No job matches",
		"--group needs-person --state waiting": "No job matches",
	} {
		requireNote(t, runJob(t, url, append([]string{"list"}, strings.Fields(flags)...)...), "", note)
	}
}

func TestAGroupAndAStateKeepTheJobsThatHaveBoth(t *testing.T) {
	plane, ids := eachKindOfJob()
	url := plane.serve(t).URL
	for flags, want := range map[string][]string{
		"--group needs-person --state pr_ready":           {ids["held"]},
		"--group ended --group failed --state cancelled":  {ids["cancelled"]},
		"--group working --state pr_ready --state queued": {ids["checked"], ids["queued"]},
	} {
		if got := idsOf(listedIn(t, requireAnswer(t, runJob(t, url, append([]string{"list", "--json"}, strings.Fields(flags)...)...)))); !slices.Equal(got, want) {
			t.Errorf("job list %s has %q, want %q", flags, got, want)
		}
	}
}

type movingPlane struct {
	*jobsPlane
	afterBoard func()
}

func (p movingPlane) ListJobs(ctx context.Context, request *connect.Request[tsunev1.ListJobsRequest]) (*connect.Response[tsunev1.ListJobsResponse], error) {
	answer, err := p.jobsPlane.ListJobs(ctx, request)
	if request.Msg.View == tsunev1.JobListView_JOB_LIST_VIEW_BOARD {
		answer.Msg = proto.CloneOf(answer.Msg)
		p.afterBoard()
	}
	return answer, err
}

func TestAJobThatMovesBetweenTwoReadsIsInTheListOnce(t *testing.T) {
	plane, ids := eachKindOfJob()
	mux := onlyServerService(atRevision(clientRevision))
	path, handler := tsunev1connect.NewJobServiceHandler(movingPlane{plane, func() {
		moved, _ := plane.find(ids["waiting"])
		moved.Job.State, moved.Job.Group = stateCancelled, inEnded
	}})
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	listed := idsOf(listedIn(t, requireAnswer(t, runJob(t, recordCalls(t, mux).URL, "list", "--json", "--group", "needs-person", "--group", "ended"))))
	slices.Sort(listed)
	if len(slices.Compact(slices.Clone(listed))) != len(listed) || !slices.Contains(listed, ids["waiting"]) {
		t.Errorf("the list has %q, want each job once", listed)
	}
}

func TestTheCountsDoNotDependOnTheGroup(t *testing.T) {
	plane, _ := eachKindOfJob()
	url := plane.serve(t).URL
	want := listedIn(t, requireAnswer(t, runJob(t, url, "list", "--json")))
	for _, flags := range []string{"--group needs-person", "--group failed", "--group ended --group working", "--group failed --state waiting", "--group ended --offset 100"} {
		got := listedIn(t, requireAnswer(t, runJob(t, url, append([]string{"list", "--json"}, strings.Fields(flags)...)...)))
		if !proto.Equal(got.Counts, want.Counts) || !slices.Equal(got.Sources, want.Sources) {
			t.Errorf("job list %s counts %v from %q, want %v from %q", flags, got.Counts, got.Sources, want.Counts, want.Sources)
		}
	}
}

func TestTheGroupsThatTheCommandReadsByStateAreThoseOfTheDomain(t *testing.T) {
	for _, state := range []jobs.State{jobs.Working, jobs.Waiting, jobs.PRReady, jobs.Done, jobs.Failed, jobs.Cancelled} {
		inAPI := tsunev1.JobState(tsunev1.JobState_value["JOB_STATE_"+strings.ToUpper(string(state))])
		for _, group := range []tsunev1.JobGroup{inFailed, inEnded} {
			states := statesOfEndedGroup[group]
			ofDomain := groupWord(group) == strings.ReplaceAll(string(jobs.Job{State: state}.Group(false)), "_", "-")
			if slices.Contains(states, inAPI) != ofDomain {
				t.Errorf("the command reads %v as %v = %v, want %v", inAPI, group, !ofDomain, ofDomain)
			}
		}
	}
}
