# Security in the code

Read this page before you change who can do something, how a step runs, or what Tsune trusts. [SECURITY.md](../../SECURITY.md) tells a team what Tsune protects. This page
gives the rules that keep it true. A change can break most of them without a failed test.

## Who can read and write

The forge decides. Tsune never lets a person do more to a repository than the forge does
([ADR 0024](../adr/0024-the-forge-decides-who-may-have-jidoka-write.md),
[ADR 0027](../adr/0027-the-forge-decides-who-may-read-a-repositorys-jobs.md)).

- **Declare it.** Each method of the API sets `(tsune.v1.access)` and
  `(tsune.v1.forge_permission)`. Add a call to `writeCalls` or `readCalls` in the access tests of
  `internal/controlplane`.
- **Check before you look.** Go through `JobAccess.Writable` or `Callers.ReadableJob` before you read
  any state. A caller who cannot read a job gets `NOT_FOUND`, so that they do not learn that it exists.
- **Filter in SQL.** Pass a `jobs.Repos` to each query that lists or counts jobs. Its zero value is no
  repository. A filter after the query shows wrong pages and totals.
- **Ask again.** Access can change while a job runs. The engine asks again before it starts a run,
  renews a token, merges, or runs a check again.
- **Fail closed.** No answer from the forge starts nothing and merges nothing. It also ends nothing
  that already started. Only a permanent refusal does.
- **Use IDs.** A login, an email or a name can move to another person. Store the account's ID, and
  compare that.
- **Two people.** Tsune asks the forge about `ActsFor`. `CreatedBy` is only a name to show.
- **Two kinds of read.** `Reads` decides what Tsune shows, and can be hours old. `ReadsAll` decides
  what leaves Tsune, and an admin is no exception. Never use `Reads` to give out a token.

A token of a role that Tsune does not know allows nothing. When a person loses a role or their account,
Tsune revokes the tokens that they own in the same transaction.

## Credentials

A step holds placeholders, not credentials. The [egress proxy](../../internal/egress) puts the value in
a request to a host that the credential is bound to
([ADR 0022](../adr/0022-credentials-stay-in-the-runners-proxy.md)).

- Never put a credential in an argument, a URL, a Git configuration file, `request.json` or an error.
  An error of a key command names the program and its exit status only.
- Never read a secret from `config.yaml` or `runner.yaml`. Its field is `yaml:"-"`.
- Put a rule for what a step may hold in `completeSteps` of `internal/agentrunner/settings.go`. Each runner runs
  these rules when it starts, so a program that fills the settings itself cannot skip them.
- The proxy fills in a header, a Basic pair or a key in a query. It never fills in a body or a path,
  because a host can publish those.
- Give a token as little as it needs. If you widen `githubapp.Permissions`, you widen what every run can
  do. A right that one call needs gets a token of its own, as `RerunPermissions` does.
- An agent gets the token that only reads. `forgeauth.ForAgent` puts it in place of the one that
  writes. Without `TSUNE_FORGE_AGENT_TOKEN`, the agent keeps the token of its step.
- To remove the tokens of a step, ask `forgeauth.HoldsToken`. It is the only complete list of the
  variables.
- Only the host of a repository can get its token. The credential helper resets each broader helper
  first.
- No command takes a setting, an address or a token from the present folder, because a repository can bring
  such a file. `settingsPath` in `internal/cli` is the one place that finds the folder.
- `state/commands.token` holds a full operator token. Send it only to the address that
  `readControlPlaneURL` gives, and only when that is a loopback address. That function trusts
  `control-plane.json` only while a control plane holds the lock on it. The revision check is no
  protection, because any program can answer it.
- The control plane holds the address that it writes there. For a wildcard in `server.listen`, that is
  `127.0.0.1`. macOS lets another program take that address beside the wildcard, so the control plane
  listens on it too, before it writes the file.
- `tsune start` releases that lock before it frees the port. Keep this order. One exception is left: if a
  listener fails by itself, its port is free for a moment before the lock goes.
- A command with `--url` sends its token only to the address that the person gave, and follows no redirect. So
  make each of its clients of the API with `newClient`.
- A runner also sends its token only to the address that it was given. It refuses each redirect in
  `bearer.RoundTrip` of `api/runner/sdk`, because `http.Client` can give back the redirect of a stream without a
  call of `CheckRedirect`.
- `http.Client` sends a body again on some redirects, and a token to each port of the same host. So the clients
  of Forgejo and of the webhook, and those that send a client secret to Linear or GitHub, have
  `redirect.WithinAddress` as their `CheckRedirect`. It follows a redirect only to the same scheme, host and
  port, and only with the same method. Give a new client with a credential the same rule.
- Report an error of such a client through `redirect.Cause`. Else it can show the whole address of a request or
  of a redirect.
- Read the token with `readCommandsToken`, which refuses a link and a file that other users can open.
- Only `tsune start` makes that token: with SQLite, or in the file of `--commands-token-file`. Never make a
  new one while the file exists, because a person who revokes it must stay in control. With SQLite,
  `tsune start` replaces only a full operator token with no owner and no end. With PostgreSQL it replaces none.
- If Tsune cannot write that file, it revokes the token that it made. No error may leave an active token that
  nobody knows of. Only a crash can, and `docs/people.md` says how to find such a token.
- The control plane and a runner give each call of `gh` its token as a value, and the call fails without one.
  Without this, `gh` uses the login that a person stored. Only `StoredToken` in `internal/forge/github` reads
  that login, and only `withGitHubLogin` calls it, after a yes. Before a part of Tsune gets the login that the
  question does not name, ask again, and keep that answer under another word in `state/gh-login`.
- The terminal interface takes `TSUNE_TOKEN` out of its environment before it starts, so that no program that it
  starts can get the token. Never import `lipgloss` or `bubbles`, because `lipgloss` runs `tmux` with the whole
  environment before `main`, in each command of `tsune`. Bubble Tea also runs `tmux` when a view has an image, or
  when it gets no color profile.
- Bubble Tea prints a panic with each secret in it. So `internal/tui` catches a panic first, and `internal/cli`
  masks its text. `guarded` in `internal/tui` does not see a command inside `tea.Batch` or `tea.Sequence`. Put
  each of those behind `guarded` too.
- `tsune forge` reads no `config.yaml`, because Git runs it in the folder of any repository.

## What the control plane does not trust

A runner reports what its steps wrote, and an agent can write any of it. The control plane decides from
its own data:

| Input | What the control plane does |
| --- | --- |
| The hand-off to merge | Takes it only from a merge gate run, at the head that it gave that run. It reads the merge policy from the factory and asks `ship.Blocker` again. |
| A review, a diagnosis or held-out tests | Shows them or gives them to the next agent. They never merge anything. It keeps held-out tests only from the merge gate run of an eval. |
| The file of linked jobs | Checks each entry against the job's projects, the step's pipelines and `max`. One bad entry starts none. |
| The commit of a home repository, the warm setup, the checks | Reads them at a commit that it picks or on the base branch, never on the job's branch. |
| A runner's first hello | Takes it as the most that this token can claim. A later hello cannot add a label. |
| The steps, tools and times of a run | Bounds them, and reports a tool name that is not a name as `other`. |
| `Origin` and `Sec-Fetch-Site` | Refuses a call of another origin to the API, the runner protocol and `/forge/`, reads and valid tokens included. A new route that answers a caller belongs in `isCall`. |
| `Host` | With `server.public_url`, takes a token only at that name, a loopback name or an IP address, because DNS rebinding needs a name. |
| `X-Forwarded-For` | Reads it from the right, and only from `server.trusted_proxies`. |
| The header of the sign-in proxy | Removes it from every request, and counts it only with the proxy's secret. |
| Text on an issue, a comment or a label | Counts it only when its author can write to the repository. Agents get it as data. |

An agent never writes to a tracker, because it reads issue text that anyone can write.

## What the runner does not trust

An earlier step can write anything in the workspace, in `.git` and in the control directory:

- Run Git only through `workspaceGit`, or with `HardenedGitEnvironment` in a step. The `.git` of a
  repository can name programs to run.
- Show and apply a saved change only through `contract.ReadCheckpoint`. Read and apply it in a
  `cleanGit`, which uses no setting, attribute or ref that a step wrote. Compare the Git IDs before a
  step starts.
- Take the base of a job only from `noteBase`, which runs right after `checkout`. Give git the whole name
  of a ref, such as `refs/remotes/origin/main`, because a tag wins over a short name.
- Take what a person allowed only from `PushAllowed` of the run request, through `ship.NamedSecrets`. A
  step can write its own `push-held.json`, but a person reads those findings before they count.
- Read a control file through `readControlBytes`, and any other file that a step can write through
  `ReadRegular`. Both refuse a link and a FIFO, and limit the size.
- Write and remove control files through `writeControlFile` and `removeControlFile`. Remove a run's
  directory with `runner.RemoveAll`.
- Take events only through `Spool`, and a container's result only with the signature of the run's
  `ResultKey`. In a container the steps run as the runner's user.
- Take the key before a step starts, after `HideFromSteps`. The runner must be the first process of the
  container, so that no step can stop it.
- Start the merge step without a shell, and with no folder that a step can write on its `PATH`. Only this
  step gets the pipe of the hand-off.
- Load only the runner's own settings of a harness. A workspace's settings can start hooks and MCP
  servers.

An approval of a push covers the push of one step. The push guard reads every commit that the push sends,
not only the net change. Its protected paths and those of the tripwire are two lists on purpose. The
push guard decides what can leave the workspace, and the tripwire decides who merges.

### The tests of each boundary

The placeholders of a run are bound in two places. A local and a Docker runner use `runner.Credentials`,
and a Kubernetes runner uses `newRun` in `internal/kuberunner/register.go`. They stay apart, because the
first keeps the values and the second sends them to the proxy of the cluster. If you change one, look at
the other.

| Boundary | The test that holds it |
| --- | --- |
| A runner token calls no method of a person | `TestARunnerTokenCallsNoMethodOfAPerson` in `internal/controlplane` |
| A placeholder gets its value only at its own hosts, on every kind of runner | `TestEveryRunnerBindsTheSamePlaceholdersToTheSameHosts` in `internal/agentrunner` |
| The proxy of a sandboxed runner opens no private address that `sandbox.reach` does not name, and never the address in `control_plane` | `TestTheProxyOfASandboxedRunnerOpensOnlyReach` in `internal/agentrunner`, `TestReachNeverOpensTheControlPlane` in `internal/egress` |
| A sandboxed step reads and writes no protected path, and a runner that would let a step move one does not start | `TestSandboxReadOpensNoProtectedPath` and `TestARunnerDoesNotStartWhenAStepCouldMoveAProtectedPath` in `internal/agentrunner`, `TestAStepReadsNeitherTheSettingsNorTheStateBesideThem` in `internal/cli` |
| Each new setting of a local runner is protected or holds no secret file | `TestEachSettingOfALocalRunnerIsProtectedOrHoldsNoSecretFile` in `internal/agentrunner` |
| No call gives a protected path or a container engine a second name | `TestNoCopyOfAFolderHoldsAProtectedPath` and `TestNoCallGivesAContainerEngineAnotherName` in `internal/agentrunner`, on macOS |
| No step can write the factory beside the settings, or the program that runs | `TestRunnerStartRefusesToLetAStepWriteTheFactory` and `TestRunnerStartRefusesToLetAStepWriteTsune` in `internal/cli` |
| No step uses the SSH agent or takes its place | `TestSandboxWriteGivesNoStepTheSSHAgent` in `internal/agentrunner` |
| The list of those hosts holds no other host | `TestATokenGoesOnlyToTheHostsOfItsForge` and `TestTheCredentialsOfARunNameTheirHostsAndNoOther` in `internal/runner`, `TestTheRunsTokensReachNoContainerOfThePod` in `internal/kuberunner` |
| A run that has no token for a repository starts no step | `TestNoRunnerStartsARunThatCannotReadARepository` in `internal/agentrunner` |
| No container of a Pod gets a token of its run | `TestTheRunsTokensReachNoContainerOfThePod` in `internal/kuberunner` |
| A result counts only with the signature of its run | `TestOnlyTheRunsKeyOpensItsResult` in `internal/runner`, `TestAResultTheRunsKeyDidNotSignIsRefused` in `internal/dockerrunner` |
| Only the next event of a run reaches the runner's log | `TestTheSpoolLeavesOutWhatFollowsAGap` in `internal/runner`, `TestOnlyTheNextEventReachesTheSpool` in `internal/kuberunner` |
| No step starts after a gate from a commit or a file that the gate did not show | `TestTheNextStepGetsTheTreeThatTheGateShows`, `TestTheNextStepGetsTheCommitsThatTheJobMade` and `TestNoStepStartsOnATreeThatTheGateDidNotSave` in `internal/runner`, `TestTheForgeGetsTheChangeThatTheGateShowed` in `internal/e2e` |
| A gate stops each secret that no person saw in the findings of a held push | `TestAPersonAllowsOnlyTheSecretsThatTheySaw` and `TestAGateStopsASecretThatCameAfterTheAllowedPush` in `internal/runner` |
| A person approves only a change that is on the page | “nobody approves a change that is not on the page” in `web/src/features/job/page.test.ts` |
| What a step left running ends before the merge step starts, and no step inherits the file that says a push was held | `TestTheEffectsOfARunKeepTheirOrder` in `internal/runner` |

## Text that leaves a run

- Mask first, then cut. A cut can leave a part of a secret that no mask finds.
- Put a pattern for a secret only in `internal/platform/mask`, so that a fix reaches every caller.
- `forge.CheckOutput` is raw, and the change's own code can write to it. Only `ship.QuoteCheckOutput`
  puts it in a prompt.
- A span, a metric label and a notification hold no text that a person or a model wrote. Before you add
  an attribute or a label, say where its values come from.
- The raw stream of a harness never leaves the runner, because it holds the input and output of tools.
- The API answers a failure on its own side with `internal error`, and logs the cause.

## Limits of the sandbox

[Runner security](../runner-security.md) says what each kind of runner protects. These limits matter
when you change `internal/sandbox`, `internal/egress` or a connector:

- A sandboxed step can reach any host over IP. The proxy of a local runner refuses private addresses,
  but nothing makes a step use the proxy.
- Check an address in the proxy, never a name, and connect to the address that you checked. A second
  lookup can give another one.
- A tool that goes around the proxy sends a placeholder. So `NO_PROXY` must never name a host that a
  credential is bound to.
- Under bubblewrap, a step also reaches each abstract socket of the host, and each socket at a path that
  it can see. Seatbelt lets it reach none outside its run, except the DNS responder.
- `Settings.protectedPaths` in `internal/agentrunner` is the list of protected paths. A program that knows
  more of them, such as a command that starts the server, adds them to `Sandbox.Deny`. Put a new secret
  file of Tsune in `state/` or `~/.tsune`, which are closed whole.
- Seatbelt takes the last rule that matches, and bubblewrap mounts in order. So the protected paths come
  after the paths that a step can use. Then the run opens again, and its read-only paths close. The
  container engines come last.
- In Seatbelt, a rule for one operation, such as `file-read-data`, wins over a later rule for
  `file-read*`. Close and open the same operation.
- The sandbox closes a path by its name. So a step must not give that path, or a folder above it, a second
  name. If you allow a new operation on files, add it to `folderCalls` in the tests of
  `internal/agentrunner`.
- `Sandbox.Unwritable` has the paths that a step can read but not write. A command that knows
  `server.factory` adds it there. A new file that decides what Tsune does belongs in this list.
- Give the sandbox a protected path as the person wrote it. It resolves the links itself, because a step
  that can change a link on the way can move the path.
- A path goes to the launcher as one argument or parameter, never as a part of a rule.
- Call a launcher by its absolute path. Refuse to start when it cannot sandbox a trivial command. Never
  run the step without it.
- `bwrap` runs without `--die-with-parent`, which would kill a step before its time to clean up ends.
- A step must never reach the socket of a container engine, because it could start a container outside
  the sandbox.
- A container on Docker's default bridge reaches what the host reaches, a cloud metadata address
  included.
- The proxy hides values in answers on a best effort. It cannot see past a WebSocket upgrade, or a value
  that the host encodes.
- The role of a Kubernetes runner can read the Secret that it names. Its code asks only for the name.

## Files that instruct agents

An agent follows `AGENTS.md` and the pages in `docs/dev/`. So the
[merge policy](../../.tsune/merge-policy.md) sends a change of them to a person. The default push guard
and the tripwire protect `AGENTS.md` by name in every folder. They do not know a page in `docs/`.
