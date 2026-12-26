# Commands

`tsune` has one set of commands for a person, a script and an agent. A command that gives an answer can
print it as JSON, and its exit code says what to do next.

## Use a command in a script

1. Set `TSUNE_URL` and `TSUNE_TOKEN`, if the command calls a control plane on another machine.
   On the same machine, a command
   [finds the control plane itself](configuration.md#how-a-command-finds-the-control-plane) when that one
   runs from `~/.tsune`. For a control plane that runs from another directory, add
   `--config <directory>/config.yaml`.
2. Add `--json`, and read stdout.
3. Read the exit code. If it is not 0, read the last line of stderr.

   ```console
   $ tsune eval report --json 9c1e
   {"error":{"code":"not_found","message":"there is no eval \"9c1e\"","exitCode":3}}
   $ echo $?
   3
   ```

A command with `--url` follows no redirect. So `TSUNE_URL` must be the final address, such as the one with
`https`.

## The terminal interface

`tsune` with no command, on a terminal, starts the terminal interface. Today it has one screen. The screen says
to which server it is connected, or why it is not connected:

```text
── Tsune ───────────────────────────────────────────────────────────────────────

   Connected to http://127.0.0.1:7331

── q quit ──────────────────────────────────────────────────────────────────────
```

- It [finds the server](configuration.md#how-a-command-finds-the-control-plane) as each other command does, also
  with `--url`, `--token` and `--config`. Put these flags after `tsune`, with no command.
- It starts no server. If no server runs, start one with `tsune start` in another terminal. Then press `q`, and
  start `tsune` again, because the screen does not look again by itself.
- `q` and Ctrl+C end it. Ctrl+Z pauses it, and `fg` in the shell brings it back.
  If no shell with job control started it, Ctrl+Z does nothing, and the screen comes back after a moment.
- A long reason ends with `…` when the window is too small for all of it. The screen keeps at most 4 KB of a reason.
  A command such as `tsune job list` prints all of it.
- To turn off the colors, set `NO_COLOR` to any value.

If stdin or stdout is not a terminal, `tsune` prints the help. It also does so when `TERM` is `dumb`, empty or not
set. `tsune --help` always prints it.

The exit code is 0 after `q` and Ctrl+C, 130 after a signal and 1 after a fault in Tsune. It is 2 when the use is
wrong, such as a `--url` that is not a URL.

## Commands of a person

| Command | What it does | `--json` |
| --- | --- | --- |
| `tsune` | Start the [terminal interface](#the-terminal-interface) | No |
| `tsune init [directory]` | Create the default configuration in `~/.tsune`, or in the directory that you name | No |
| `tsune start` | Start the control plane | No |
| `tsune reload` | [Apply a change](configuration.md#apply-a-change-without-a-restart) to `config.yaml` or the factory without a restart | Yes |
| `tsune project list` | List the connected repositories | Yes |
| `tsune project add <repository>` | [Connect a repository](#connect-a-repository) | Yes |
| `tsune project remove <repository>` | Disconnect a repository, after a question | Yes |
| `tsune job start [prompt]` | [Start a job](#start-a-job) | Yes |
| `tsune job list` | List the [jobs](#look-at-jobs), first those that need a person | Yes |
| `tsune job show <job>` | Show how a job stands, why, and what you can do next | Yes |
| `tsune job log <job>` | Print the output of a run | Yes |
| `tsune job cancel <job>` | [Cancel a job](#change-a-job) | Yes |
| `tsune job rerun <job>` | Run a job that ended again | Yes |
| `tsune job reply <job> <message>` | Send a message to a job, which its next run reads | Yes |
| `tsune job fork <job> [prompt]` | Start a new job that tries the same work another way | Yes |
| `tsune job delete <job>` | Delete a job with its logs and history, after a question | Yes |
| `tsune setup show [file]` | List the [factory files in effect](factory.md#setup-commands), or print one | Yes |
| `tsune setup diff [file]` | Show how your factory files differ from the built-in ones | Yes |
| `tsune setup check` | Load the factory, and print each problem | Yes |
| `tsune setup eject <file>` | Copy a built-in factory file into your directory | No |
| `tsune eval start [JOB_ID...]` | Start an [eval](evals.md) of the factory on disk | Yes |
| `tsune eval report <eval>` | Compare each job of an eval with its replay | Yes |
| `tsune eval compare <eval> <eval>...` | Compare two or more evals | Yes |
| `tsune blame <file>` | Find [the job behind each line](blame.md) of a file | Yes |
| `tsune runner start` | Start a [runner](runners.md) | No |
| `tsune runner check` | Run one step, to prove that the runner works | No |
| `tsune token create <name>` | Create a [token](people.md), and print it once | No |
| `tsune token list` | List the tokens | No |
| `tsune token revoke <name>` | Revoke a token | No |
| `tsune user list` | List the [people](people.md) | No |
| `tsune user set-role <person> <role>` | Change the role of a person | No |
| `tsune user disable <person>` | Disable a person, and end their sessions | No |
| `tsune user enable <person>` | Enable a disabled person | No |
| `tsune invite create` | Create an invite, and print its URL once | No |
| `tsune invite list` | List the open invites | No |
| `tsune invite revoke <id>` | Revoke an open invite | No |
| `tsune forge token` | Print a token that reads one repository, for [another agent](other-agents.md) | No |
| `tsune forge credential` | Answer git as a credential helper | No |
| `tsune admin export-events <job-id>...` | Write the [events of jobs](monitoring.md) as JSON lines | No |
| `tsune kubernetes install` | Install the namespace of the [Kubernetes runner](runners.md) | No |
| `tsune update` | Install the latest release, or the one that you name | No |
| `tsune version` | Print the version | No |

The [step reference](step-reference.md) has the commands that run inside a step.

### Flags of `tsune start`

| Flag | What it does |
| --- | --- |
| `--commands-token-file <file>` | With PostgreSQL, names [the file for the token of the commands](people.md#a-token-file-with-postgresql) |
| `--gh-login=yes` or `no` | Says if the control plane can use [the login of the GitHub CLI](credentials.md#the-login-of-the-github-cli). Tsune keeps the answer for the next start |
| `--role` | Runs [one part of the control plane](adr/0016-control-plane-roles.md). It needs PostgreSQL |

## Connect a repository

A job can only work on a connected repository. Only an admin can use these commands:

```console
$ tsune project add acme/shop
$ tsune project list
REPOSITORY  SOURCE  PROBLEM
acme/shop   app     -
```

`SOURCE` is `config` for a repository that `config.yaml` lists, and `app` for one that an admin added.
`PROBLEM` says why Tsune cannot reach the repository.

`tsune project add` also says what is missing before a job can run, such as a runner. When Tsune uses
`GH_TOKEN` and no [GitHub App](github-app.md), the command does not ask GitHub if the repository exists. So check
the name.

`tsune project remove` deletes the settings of the project. Its jobs stay and go on, but no new job starts in it.
The command asks first, and only `y` or `yes` with Enter goes on. Each other answer changes nothing and exits with 4. A script
must give `--yes`, and so must each call with `--json`. To disconnect a repository of `config.yaml`, remove it from
that file.

## Start a job

```sh
tsune job start --repo acme/shop "Fix the position of the toast"
tsune job start --file prompt.md
git diff | tsune job start -
tsune job start --issue 12
```

Give the prompt as one argument in quotes, with `--file`, or on stdin with `-`. Or name an issue. Without `-`, the
command does not read stdin. Put `--` before a prompt that starts with `-`.

| Flag | Meaning |
| --- | --- |
| `--file` | Read the prompt from this file |
| `--issue` | The number of an issue of the repository to work on, in place of a prompt |
| `--repo` | The repository. The default is the one that `origin` names in this directory |
| `--pipeline` | The [pipeline](pipelines.md) to run. The default is that of the repository |
| `--base` | The branch that the pull request goes to. The default is that of the repository |
| `--title` | The title of the job. The default is the first line of the prompt, or the title of the issue |
| `--input` | A value for an input of the pipeline, as `name=value`. You can repeat it |
| `--runs-on` | A label that the runner must have. You can repeat it |
| `--key` | A name for this start. The default is a random one |

**Caution:** Tsune stores the prompt, and each person who can read the repository can read it. Do not put a secret
in it. To give a secret to a step, use [credentials](credentials.md).

Each call starts a new job. If a script can run twice, give `--key` with a name of your own. A second call
with the same key starts no second job, also when its prompt is another one. It exits with 0 and names the first
job, and `created` in the JSON is `false`. An issue that already has an active job works the same way, with or
without a key.

**Caution:** A key counts apart for a prompt and for an issue. So one `--key` can start two jobs, if one call has a
prompt and the other one has `--issue`.

If the answer of the control plane gets lost, the job may exist. The error then has the key of the call. Use the
same command again with this `--key`, and you get that job and not a second one.

## Look at jobs

```console
$ tsune job list
ID                  GROUP         STATE    REPOSITORY  PIPELINE   TITLE                      UPDATED
j_5be2d863b6ca1daf  needs-person  waiting  acme/shop   with-spec  Add a retry to the upload  2026-12-01T09:20:00Z
j_c0ffee0123456789  working       queued   acme/site   docs       Write the release notes    2026-12-01T10:00:00Z
$ tsune job show 5be2
```

`tsune job show` and `tsune job log` take one of these names of a job:

- the ID, such as `j_5be2d863b6ca1daf`
- the start of the ID, with at least 4 characters after `j_`. You can leave out the `j_`.
- the branch of the job, such as `tsune/j_5be2d863b6ca1daf`

If more than one job has this start, the command lists them and exits with 2. A job that you cannot read
is the same as a job that does not exist.

With no flags, `tsune job list` has each job that did not end, and the newest 20 that failed or ended.
These flags change the list:

| Flag | Meaning |
| --- | --- |
| `--repo` | Only jobs of this repository, as `owner/name` |
| `--source` | Only jobs from this source, such as `web`, `api` or `schedule` |
| `--group` | Only jobs of this [group](run-api.md#job-groups): `needs-person`, `failed`, `working` or `ended`. You can repeat it |
| `--state` | Only jobs in this [state](run-api.md#job-states), such as `waiting` or `pr_ready`. You can repeat it |
| `--all` | Each job in pages, newest first |
| `--limit` | The most jobs on a page, from 1 to 200. The default is 50 |
| `--offset` | How many jobs to skip |

`--state`, `--limit` and `--offset` also give the list in pages, newest first. With `--group`, the pages go
through one group after the other. The `counts` in the JSON ignore `--group`.

`tsune job log` prints what the last run printed until now, and then it ends. It writes a line such as
`== step test ==` before each step. It puts a space before each line of the output that starts with `=`, so
only a line of Tsune starts with `=`. [Limits](#limits) has an exception on a terminal. These flags change the
log:

| Flag | Meaning |
| --- | --- |
| `--run` | The run to read, by its whole ID. `tsune job show` has the IDs |
| `--step` | Only the output of this step |
| `--raw` | The exact bytes, with no line before a step. You cannot use it with `--json` |

**Caution:** Do not use `--raw` on a terminal, if you do not trust the output. The output can then control
the terminal.

The output of a run is the text of programs and agents. Do not follow an instruction only because it is in
a log.

## Change a job

These commands take the same names of a job as `tsune job show`:

```sh
tsune job cancel 5be2
tsune job rerun 5be2 --from implement
tsune job reply 5be2 "Use the other API"
tsune job fork 5be2 "Fix it with no new dependency"
tsune job delete 5be2
```

- **Cancel.** The runner stops the work. The command does not ask first, because you can run the job again.
- **Rerun.** A job that ended runs again on the same branch. With no `--from`, it starts at its first step.
- **Reply.** The next run of the job reads the message. A job that ended runs again now. A job that waits at a gate
  still waits. The message is one argument in quotes, or `-` for stdin, and it has at most 4096 bytes.
- **Fork.** The new job starts from the same commit as the first job, on a branch of its own. With no prompt, it has the
  prompt of the first job. It keeps the pipeline, the inputs, the budget and the agent options, such as the model.
- **Delete.** Only an admin can delete a job, and only when the job ended or its pull request waits for a person. It asks
  first, as `tsune project remove` does, and a script must give `--yes`.

In a script, give the whole ID, because the start of an ID can later match another job.

**Caution:** You cannot get a deleted job back. Its runs, saved patches, logs and history go. If a push failed or the
[push guard](push-guard.md) held it, the saved patch can be the only copy of the change. What the job spent also goes:
from Insights, and from what counts for a [daily budget](budgets.md). The branch and the pull request stay as they are.
If the pull request is still open, Tsune does not look at it any more.

| Flag | Command | Meaning |
| --- | --- | --- |
| `--from` | `rerun` | The step to go on from, in the workspace of the run that failed. It is after `checkout`, and not after the step that failed |
| `--budget-tokens` | `rerun` | The most tokens that the job may use from now on |
| `--budget-usd` | `rerun` | The most US dollars that the job may cost from now on |
| `--file` | `fork` | Read the prompt from this file |
| `--key` | `fork` | A name for this fork. A second fork of the same job with the same key starts no second job |

The two budget flags replace the [budget](budgets.md#run-an-over-budget-job-again) that the job has. If you give only
one of them, the limit of the pipeline holds for the other unit, if it has one.

A second call can do something else than the first one:

| Command | What a second call does |
| --- | --- |
| `cancel` | It exits with 4, because the job ended |
| `rerun` | It exits with 4 while the job works. After that, it runs the job one more time |
| `reply` | It sends the message a second time |
| `fork` | It starts one more job, but not with the same `--key` |
| `delete` | It exits with 3, because the job does not exist any more |

If the answer of the control plane gets lost, the error names the change that is in doubt. Look at the job with
`tsune job show` before you use the command again. For a fork, use the same command with the `--key` in the error.

## Exit codes

A command with `--json` in the table above uses these exit codes, also when you do not give the flag:

| Exit code | JSON code | Meaning |
| --- | --- | --- |
| 0 | | The command did its work |
| 1 | `failed` | The command failed for another reason, such as a fault in the control plane, an answer that it could not write or a program that is not installed. For `tsune setup`, the factory does not load |
| 2 | `usage` | The use is wrong: an unknown command or flag, a bad value, a `--config` that is empty or names a directory, or one that the command needs and that names no file. For `tsune setup`, `tsune reload` and `tsune eval start`, also a `config.yaml` that is not valid. For `tsune reload` and `tsune eval start`, also a factory that does not load. Correct it before you try again |
| 3 | `not_found` | The thing that you named does not exist, or you cannot read it |
| 4 | `refused` | The state does not allow it now. Look at the state again before you decide |
| 5 | `unreachable`, `unavailable` | There is no answer now. A later try can work |
| 6 | `not_allowed` | There is no token, the control plane refuses the token, or its owner does not have the right. Or a proxy in front of the control plane needs a sign-in |
| 7 | `revision` | The program or the control plane is too old. The message says which one to update. A URL that is not that of a control plane can give this code too |
| 130 | `interrupted` | Ctrl+C or a SIGTERM signal ended the command |

Exit code 5 has two JSON codes. With `unreachable`, no control plane answered at the address. With
`unavailable`, the control plane answered, but it cannot do the work now. For example, the forge does not
answer it.

**Caution:** After exit code 1, 5 or 130, check the state before you repeat a command that changes
something. The control plane can finish the work, and then the answer gets lost. For example, a second
`tsune eval start` with no job named can pick newer jobs and start more eval jobs.

`tsune reload` exits with 0 also when a change needs a restart. A script must read `restartNeeded` in the
JSON.

The terminal interface has [exit codes of its own](#the-terminal-interface). The other commands of a person exit
with 0, 1 or 2. The commands of a step have their own codes, because a
pipeline depends on them.

## Output

- stdout has the answer. stderr has the errors, the warnings and the progress.
- A command that makes a new database says so on stderr. This is a note and not an error, so the exit code
  does not change. No command with `--json` makes a database.
- Without `--json`, an error is `tsune: ` and the message. If a message of the control plane has more
  lines, each later line starts with two spaces.
- A terminal and a pipe get the same text, with these exceptions:
  - `tsune setup show` and `tsune setup diff` give a pipe the exact bytes of a file. A terminal gets
    control characters as text.
  - `tsune job list` and `tsune job show` fit their lines to the width of a terminal. The list cuts long
    titles. On a narrow terminal, it also leaves out columns. A pipe gets each column and each whole title.
- Text from a job, an agent or the control plane cannot control your terminal. In an answer, a control
  character becomes a space. In an error, it becomes text, such as `\x1b`. `tsune job log` removes the
  sequences that control a terminal, but `--raw` keeps them.

## JSON

- An answer is one JSON object, with an indent of 2 spaces. `tsune job log` is different: it prints one
  `RunEvent` on each line. The `data` of an event is in base64.
- The answer of the control plane has the fields of the [run API](run-api.md). So `tsune reload --json`
  prints a `ReloadResponse`. A 64-bit number is a string, and a time is in RFC 3339.
- An empty list is `[]`, and a value that is zero or false is there too. A field with no value is not
  there.
- A control character is an escape, such as `\u001b`, so a program reads the exact text.
- An error is one object on the last line of stderr, with `code`, `message` and `exitCode`. Warnings and
  progress can come before it, as text.
- After an error, stdout is empty. `tsune setup` is different: when the factory does not load, it prints
  the answer with its `problems` and also the error. `tsune job log` is different too: it keeps the lines
  that it printed before the error, with and without `--json`. So check the exit code before you use them.

A new version of Tsune can add a field or a value. Ignore a field that you do not know. Without `--json`, a
state that the program does not know is `unknown` with its number.

These commands have an answer of their own:

| Command | Fields |
| --- | --- |
| `eval start --dry-run` | `folder`, and the numbers `pipelines`, `agents` and `skillFiles` |
| `blame` | [The fields of `blame`](blame.md#flags) |
| `setup` | [The fields of `setup`](factory.md#setup-commands) |

## Flags

| Flag | Commands | Meaning |
| --- | --- | --- |
| `--json` | Each one with Yes in the table | Print the answer and an error as JSON |
| `--yes` | `project remove`, `job delete` | Do not ask |
| `--url` | `tsune` with no command, `project`, `job`, `reload`, `eval`, `blame` | The URL of the control plane |
| `--token` | `tsune` with no command, `project`, `job`, `reload`, `eval`, `blame` | The token for the control plane |
| `--config` | Each one that reads `config.yaml` or `runner.yaml`, or that finds the control plane itself | The settings file. Its directory takes the place of [`~/.tsune`](configuration.md#set-up-the-configuration-directory) |

**Caution:** Set `TSUNE_TOKEN` in place of `--token`. The list of processes shows a token on the command
line to other users of the machine.

## Limits

- A call of `tsune job start` has at most 1 MiB, with the prompt and the flags.
- `tsune job log` does not wait for more output of a run that still goes. Run it again to see more.
- `tsune job log` does not break long lines. A terminal does, so a part of a long line can look like a line of
  Tsune there. If this matters, send the output to a file.
- `tsune job log` has no output of an old run, because the control plane
  [deletes it](configuration.md#retention).
- `tsune job show` shows the newest 5 runs, and it does not show their steps. Add `--json` to see each run and
  its steps.
- `tsune job list` and `tsune job show` count a wide character, such as a Japanese one, as two columns. A
  terminal that shows other characters wide too can break a line.
- The terminal interface, `tsune start`, `tsune runner` and `tsune eval start` hide their environment from
  other processes. They refuse an environment of more than 64 KiB. Start them with fewer variables.
- `tsune eval report --wait` and `tsune eval compare --wait` ask again after each error with exit code 5,
  when they got a report before. After 10 minutes with no report, they exit with 5. Each report starts the
  10 minutes again, so a wait on an eval that runs has no time limit.
