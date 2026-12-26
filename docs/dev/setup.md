# Set up and contribute

Tsune is one Go binary with an embedded React web app. You build it with `just`, and `just check`
runs most of what CI runs. [Architecture](../../ARCHITECTURE.md) shows the parts, and
[Change paths](change-paths.md) lists the files that a common change touches.

## Set up a machine

1. Install Go, Node.js with npm, `just`, the GitHub CLI and Git, at the versions in
   [`.tool-versions`](../../.tool-versions).
2. If you run the TLA+ [formal checks](#formal-checks), install Java 11 or newer.
3. If you change the web app, run `npx playwright install --with-deps chromium` once on Linux. On
   macOS and Windows, start Docker instead.

### Use the dev container

[`.devcontainer/`](../../.devcontainer) has the tools of step 1. It has no agent CLIs and no browsers.

1. Open a clone of the repository, not a git worktree. The container does not mount the folder that a
   worktree's `.git` names, so git fails inside it.
2. Start the container with VS Code's Dev Containers extension, GitHub Codespaces or this command:

   ```sh
   npx @devcontainers/cli up --workspace-folder .
   ```

3. Run jobs from a runner on the host, where your agent logins are.
4. Run `just e2e` on the host. A browser in the container would render fonts differently from the
   baselines.

## Build and run Tsune

**Caution:** Never point experiments at live state. Use a repository that you control, and a token for
a bot account.

1. Run `just build`. It builds the web app, embeds it and writes `bin/tsune`.
2. Make a config directory beside the checkout:

   ```sh
   mkdir -p ../tsune-dev && ./bin/tsune init ../tsune-dev
   ```

3. Set `github.repositories` in `../tsune-dev/config.yaml`. Set `github.handle` too, if Tsune must
   not work as the account of `GH_TOKEN`.
4. Run `just local`. It starts the control plane and a runner from that directory.

If you do not need the web app, run `go build ./cmd/tsune`. This needs no Node.js. The binary serves a
page that says how to build the web app, and everything else works.

## Change the API

`api/tsune/v1/*.proto` defines the public API ([ADR 0003](../adr/0003-api-contract.md)). The Go
messages, the Connect handlers and the TypeScript client come from it.

1. Change the `.proto` file.
2. Give each new method an `(tsune.v1.access)` option and a `(tsune.v1.forge_permission)` option.
   [Security in the code](security.md#who-can-read-and-write) says what else a method needs.
3. Run `just generate`, and commit its output.
4. Fix each place where `npm run build` fails.
5. Give the change its API revision, as [Change paths](change-paths.md#change-the-api) says.

The runner protocol in `api/runner/v1` is Go types, and has a
[specification](../runner-protocol.md). Change the specification, the types and the conformance suite
together. Each case of the suite quotes the sentence that it checks. If a feature is optional, its case
runs only for a runner whose hello offers it. Test a behavior of the protocol in the suite, not in one
runner's own tests. Keep the names that `api/runner/sdk` exports few, because runners outside Tsune use
them.

## Change a query or the schema

Each module that owns tables has its queries in a `queries/` folder
([ADR 0005](../adr/0005-typed-queries-with-sqlc.md)).

1. Put a query that reads the same on SQLite and PostgreSQL in `shared.sql`.
2. If the two engines need different SQL, put one copy in `sqlite.sql` and one in `postgres.sql`, under
   the same name.
3. If you need a new column or table, add a migration `NNNNN_name.sql` to both folders in
   `internal/database/migrations`. Use the same name in both, and only a `-- +goose Up` section.
4. Run `just generate`, and commit its output.

Store each time with `database.Stamp`, because the queries compare times as text.

CI generates the code again, and fails when it differs from the committed files. The tools that write
it are in `internal/tools`.

## Tests

[`scripts/test-tiers.txt`](../../scripts/test-tiers.txt) puts each package with tests in one tier:

| Tier | Recipe | What its tests may do |
| --- | --- | --- |
| unit | `just test-unit` | Run pure Go: no database, no subprocess, no server. The tier takes seconds. |
| contract | `just test-contract` | Check code against what it depends on or promises: the stores, forges against their fakes, the API, runner conformance, the architecture rules |
| e2e | `just test-e2e` | Run the whole system: the built binary, and the control plane with a real local runner |

Put a new package in the cheapest tier that its tests fit. To test pure logic as a unit, move it out of
a package that needs a database, `git` or a server.

- `just test` runs every tier with the race detector, as the Linux tests of CI do. Run it if you change
  code that starts goroutines. `just` leaves the race detector out of SQLite's own code, which is slow
  with it.
- Put new tests of the control plane in `controlplane_test`, with `planetest`. Put new tests of the
  engine in `engine_test`.
- A test uses fakes, never a real forge or model. `internal/fakegh` is the fake `gh`, and
  `internal/fakeforgejo` is the fake Forgejo. A new call needs an answer there that matches the real one.
- A test that puts a fake `claude` on `PATH` must also take `claude-agent-acp` off it. Otherwise the
  runner uses the real adapter.
- A test that changes the environment of its process cannot call `t.Parallel`. Its package splits its
  tests into processes with `internal/splittest`.
- A test must not reach port 7331, where a person can have a control plane. If its package starts a server, a
  runner or a step, its `TestMain` calls `internal/porttest`, which refuses the request and fails the tests.
  The end-to-end tests build `tsune` with the tag `porttest`, so the servers, runners and steps that they start
  have the guard too. It does not cover another program, such as `curl` in a step, or the connections that the
  egress proxy makes. Give these an address of their own.
- A test must not use the login that a person has in the real `gh`. In `internal/cli` and `internal/e2e`, the
  `TestMain` calls `fakegh.Refuse`, so a test that forgets `fakegh.Install` fails.
- `internal/terminaltest` is the terminal for a test of a command that asks a person a question. Its `Replay`
  gives the screen that the output of a program draws, and what the program left on.
- The sandbox tests fail or skip inside another sandbox. Run them outside one.

| Variable | Use |
| --- | --- |
| `GORACE=atexit_sleep_ms=0` | Set it when you run `go test -race` yourself. Without it, each process sleeps a second before it exits. |
| `TSUNE_TEST_PROCESSES` | Limits the test processes that run at once on the machine. `1` runs each package in one process. |
| `GIT_CONFIG_GLOBAL=/dev/null` | Set it on a machine that signs commits. |
| `TEST_POSTGRES_URL` | Runs the store tests on PostgreSQL instead of SQLite. Its user must be able to create databases. |
| `TSUNE_TEST_ONLY_POSTGRES=1` | Skips the tests that open only SQLite |

### Which level tests a behavior

This table is about jobs. Test each case of a behavior at the level that owns it. A test at another level
shows that the parts work together, so one good case is enough there.

| Level | Owns |
| --- | --- |
| `internal/jobs`, `internal/runs` | The rules: each state, count, backoff and message that an event leads to |
| `internal/jobs/store` | What a transaction writes and reads back, locks, leases, unique indexes, stale requests, events and outbox rows |
| `internal/engine` | The event that a report or a deadline becomes, what a run request holds, and the workflow across a restart |
| `internal/controlplane` | Status codes, limits of a request, access and the audit log |
| `internal/e2e` | A few whole journeys with the real runner |

Before you delete a test because another level has the case, break the code. A test at the level that
owns the behavior must fail. A test of a lock, an access check, a crash or real time is not a duplicate.

### Tests that you run by hand

| To check | Run |
| --- | --- |
| Step users, as root on Linux | In `internal/agentrunner`: `go test -c .`, then `sudo TSUNE_TEST_PROCESSES=1 ./agentrunner.test -test.run StepUser` |
| The protocol on real Docker | `TSUNE_TEST_DOCKER_IMAGE=<image> go test -run '^TestProtocolConformanceOnRealDocker$' ./internal/agentrunner`. Build the image with `docker build --target runner -f deploy/docker/Dockerfile -t <image> .` On a Mac, set `TMPDIR` to a folder in your home. |
| A control plane on a wildcard address | `TSUNE_TEST_WILDCARD=1 go test ./internal/cli`. It opens ports to the network for a moment, so a normal run skips these tests. CI runs them. |
| Real ACP agents | `TSUNE_ACP_AGENTS='opencode acp,gemini --experimental-acp' go test -run '^TestACPAgents$' -v ./internal/e2e` |
| Several API replicas | `TSUNE_E2E_API_REPLICAS=3 TEST_POSTGRES_URL=<url> go test ./internal/e2e` |
| The [service level objectives](../slo.md) | `TSUNE_LOAD=1 TEST_POSTGRES_URL=<url> go test -run '^TestLoad$' -timeout 20m ./internal/e2e` |

### Golden files

`go test <package> -update` rewrites the golden files of `./internal/jobs`, `./internal/runs` and
`./api/runner/v1`. Read the diff before you commit it. It is a change in behavior, or a change to the
wire.

## Architecture rules

`go test ./internal/archtest` checks the imports, the size of files and the test tiers. It reads the
files that git tracks, so stage a new file first.

- Fix a forbidden import: move the code, or let the module that imports define an interface. Never widen
  `mayOnly` to make the test pass. Add a rule for a new module.
- Only tests and packages named `*test` import a package named `*test`.
- `oversized` only shrinks. If a listed file shrinks, lower its entry. Never add a file.
- [`scripts/docs-tests.txt`](../../scripts/docs-tests.txt) lists the packages whose tests read a doc. The
  test finds the usual ways to open one. If a test finds a doc another way, list its package by hand.

## Formal checks

Each folder in `.tsune/verify/` has a check of Tsune's own core. Its `SKILL.md` names the code that it
covers, its command and the commit that it last described (`sync_commit`).

1. Run the checks that your change touches with [`tsune verify`](../checks.md#formal-checks). It
   reports a check that passes as drifted until your change updates it.
2. Stage each new file, because the next command copies only the files that git tracks.
3. Run `just verify-mutants [name...]`. Each check must fail on each broken version in its `mutants/`
   folder.

A check in Go calls the real code. A TLA+ model only describes it, so its page lists where the two
differ. `scripts/tlc.sh` runs a model. It downloads the pinned `tla2tools.jar` once.

## Open a pull request

1. Add tests for the behavior that you changed.
2. If a part, a boundary or a contract changes, update [Architecture](../../ARCHITECTURE.md).
3. Run `just check`. A second run tests only the packages that your change reaches.
4. Title the pull request as a [Conventional Commit](../releasing.md#commit-titles).
5. Say in the description what you verified. If a screen changed, show it before and after.

### CI checks

[`scripts/ci_changes.py`](../../scripts/ci_changes.py) picks the checks that the changed files need:

| Check | Runs for a change of |
| --- | --- |
| `Linux checks`, `Linux tests` | Any code |
| `Image builds` | A Dockerfile of a deployment, or how the web app is built and embedded |
| `macOS checks` | The runner side, without `internal/cli` and `internal/tui`, or a file for macOS |
| `PostgreSQL 16 tests` | A package that the job tests, a store or SQL |
| `Web UI checks` | The web app or `docs/design-system/` |
| `Formal checks` | A file that a formal check covers, or the test that holds its search |
| `Site checks` | `site/`, or a file that the checks of the [site](../public-site.md) read, such as `README.md` |
| `Docs checks` | Only docs or the site |

- A change of `go.mod`, `.tool-versions` or the CI workflow runs them all. So does a file in a place that
  no rule of the script knows, such as a new folder at the root. The required check `check` fails unless
  each needed check passed.
- A deleted or moved file in `internal/` or `api/` also runs them all, apart from two. `macOS checks` and
  `Formal checks` follow the old and the new path of the file.
- `macOS checks` tests only the runner side, the commands and the screens for a pull request. The
  run of each day and the run before a release test every package there.
- A draft skips `macOS checks`, because GitHub has few Macs. They run when you mark it as ready.
- All checks also run each day on `main` and before a release, but not after a merge. So a fault on
  macOS or PostgreSQL can reach `main`, but not a release. To run them all on a branch, start the `CI`
  workflow by hand.
- In a stack, each pull request runs the checks for its own files.
- `Writing` only warns.

## Update a dependency or a tool

1. Read the upstream release notes.
2. Keep each manifest and its lockfile in sync.
3. Pin a workflow action to a full commit SHA, then a version comment. Never replace the SHA with a tag.
4. For a tool, change `.tool-versions`. Then run `python3 -m unittest scripts/test_toolchain.py`, which
   lists each other place that pins it.

Dependabot's pull request for a new Go or Node.js version fails that test until you change
`.tool-versions` and `go.mod` on its branch.
