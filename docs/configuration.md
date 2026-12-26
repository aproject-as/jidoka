# Configuration

Tsune reads its settings from three places: the [factory files](factory.md), the control plane's
`config.yaml` and each runner's `runner.yaml`. All of them are YAML. This page lists every key of
`config.yaml` and `runner.yaml`, with its type and default. An unknown key stops startup, and the
error names the key and its line.

Tsune looks in `~/.tsune`, or in the directory of the file that `--config` names. It never looks in the
directory that you are in, so a cloned repository cannot say what Tsune runs. Both files are optional in
`~/.tsune`: with no file, each setting has its default.

## Set up the configuration directory

1. Run `tsune init`, or `tsune init <directory>` to use another directory than `~/.tsune`.
   It writes commented copies of `config.yaml` and `runner.yaml` into the directory, and makes
   `state/`. It adds `/state/` to `.gitignore`, so a clone hides the state before the first command.
2. To set the address, run `tsune init` with `--listen` and `--public-url`.
   They set `listen` and `public_url` in a `config.yaml` that `init` creates. They leave a
   `config.yaml` that exists alone.
3. If you want a history of the files, put the directory in git, together with the factory.
4. If you named a directory, read [Use another directory](#use-another-directory).
5. To keep state off the checkout, set `database` or `data_directory` to another place, such as
   `/var/lib/tsune`.

Do not put a secret in `config.yaml` or `runner.yaml`. Tokens come from the environment or from a
token file.

## Use another directory

Without `--config`, no command finds a directory other than `~/.tsune`. So a `tsune start` without it makes a
new `~/.tsune` with an empty database.

To keep the directory where it is, name its files in each command:

- `tsune start` and the other commands take `--config <directory>/config.yaml`.
- `tsune runner start`, `tsune runner check` and `tsune kubernetes install` take
  `--config <directory>/runner.yaml`.

To use the directory as `~/.tsune` instead:

1. Stop the control plane and the runner.
2. If `~/.tsune` exists, give it another name.
3. Run `mv <directory> ~/.tsune`.
4. In `config.yaml` and `runner.yaml`, correct each absolute path that names the old directory.
5. Start the control plane and the runner without `--config`.

## Apply a change without a restart

1. Edit `config.yaml` or a file in the factory directory.
2. Run `tsune reload`. For a directory other than `~/.tsune`, add `--config`:

   ```sh
   tsune reload
   ```

   The command prints what changed. Queued and running jobs go on without a break.
3. If the command names settings that need a restart, restart the control plane.
   The [restart list](#settings-that-need-a-restart) names them.

If anything in `config.yaml` or the factory is not valid, the control plane refuses the reload. It
keeps what it had, and returns the error. The command then exits with 2.
[Commands](commands.md#exit-codes) has the other exit codes, and says what `--json` prints.

To reload a control plane on another machine, pass both `--url` and `--token` to `tsune reload`, or
set both `TSUNE_URL` and `TSUNE_TOKEN`. A program can call `tsune.v1.PipelineService/Reload` with a full
operator token.

### Reload from the web app

1. Open Pipelines, Agents, Automations or Evals.
   If the factory directory differs from the factory that the control plane runs, these pages
   name the changed files. A changed pipeline's page names them too.
2. Select **View diff** to see the changes.
3. To try the changes on past jobs first, select **Run eval**.
   It starts an eval of the changes on the server, as [evals](evals.md) describe. Only an admin
   sees this button.
4. Select **Reload**.
   It applies `config.yaml` too, as `tsune reload` does. Only an admin sees this button.

If the changed files do not load, or `config.yaml` refuses them, the web app says why in place of
the buttons. It shows the error that `tsune reload` would show.

## Files and paths

```text
~/.tsune/
  config.yaml          the control plane
  runner.yaml          a runner
  factory/             your files, over the built-in ones
  factory/pipelines/   pipelines (supports extends, inputs, gates, triggers, and harness/model overrides)
  factory/agents/      agents
  factory/prompts/     prompts
  factory/scripts/     scripts
  state/               the state, with a .gitignore of its own
```

`tsune start` and `tsune init` make `~/.tsune`, with mode `0700`. No other command makes it. Without `HOME`, or
with a relative path in it, Tsune has no `~/.tsune`, so name the file with `--config`.

A command that reads a file from `--config` stops when the file does not exist. `tsune reload`, `tsune blame`
and the `tsune eval` commands only look in the directory of that file for the control plane that runs from it.
So they do not need the file. Only `tsune eval start` without `--factory` reads it. An empty `--config` and a
directory in it are errors for each command.

If a file is a link to nothing, a directory or not valid, a command that reads it stops with an error and does
not use the defaults.

A command that makes the database prints `made a new, empty database at <path>` on stderr. If you expect jobs
there, check the folder and `server.database`.

Tsune reads a relative path in either file from the file's own directory. By default, Tsune
writes everything under `state/` beside the configuration: the database, the runner token, the
[token for the commands](people.md#the-token-for-the-commands-on-this-machine) and the run workspaces.

Each command that writes to `state/` first puts a `.gitignore` with the line `*` in it. If a `state/` folder
looks like one of yours, the command stops and changes nothing there. Tsune takes the folder for one of yours
in these cases:

- Its `.gitignore` has no line `*`, has a line that starts with `!`, or is a link.
- It has no `.gitignore` or an empty one, and it holds files but no `runner.token`, `commands.token` or
  `control-plane.json`.

Then choose another folder for the configuration. If the folder holds only the state of Tsune, make
`state/.gitignore` a file with only the line `*`.

A pipeline can inherit from another pipeline with `extends: <pipeline>`. It can set its own
`harness` and `model`, for the whole pipeline or for one step, and copy no agent or script.
[Pipelines](pipelines.md#extends) describes `extends`.

## Control plane: config.yaml

The control plane reads its GitHub token from `GH_TOKEN`, unless `github.app` is set. With
`github.app`, it makes short-lived tokens from the [GitHub App](github-app.md) for its own calls
and for each run, and it needs no `GH_TOKEN`.

```yaml
server:
  listen: 127.0.0.1:7331
  # public_url: https://tsune.example.com
  database: state/jobs.db
  # factory: factory
  default_pipeline: default
  run_timeout: 60m
  # queue_timeout: 4h
  # retention_days: 30
  # output_retention_days: 7
  # checkpoint_retention_days: 7
  # tls_cert: /etc/tsune/tls.crt
  # tls_key: /etc/tsune/tls.key

github:
  handle: tsune-bot
  repositories: [owner/name]
  steward_retries: 2
  # review_bots: ["coderabbitai[bot]"]

# github_issues:
#   label: tsune
#   # repositories: [owner/name]
#   # pipeline: default
#   # in_progress_label: in-progress
#   # poll_seconds: 60
#   # max_jobs_per_hour: 10
#   # allowed_apps: [41898282]   # apps whose labels start jobs

# forges:
#   - host: git.example.com
#     kind: forgejo
#     handle: tsune
#     repositories: [team/app]
#     token_env: FORGEJO_TOKEN
#     # issues: {}

# projects:
#   owner/name:
#     auto_merge: true
#     max_running_jobs: 2
#     daily_budget: { usd: 50 }
#     home: owner/home

# notify:
#   webhook: https://hooks.slack.com/services/...

# telemetry:
#   otlp_endpoint: http://localhost:4318
#   metrics_listen: 127.0.0.1:9464
```

### Server settings

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `server.listen` | host and port | `127.0.0.1:7331` | The address for the web app, the API and the runners. An address that is not loopback needs `public_url` or `auth.allow_token_only_public`, or the control plane refuses to start. See [Listen address](#listen-address) |
| `server.public_url` | URL | none | The base URL of the web app, such as `https://tsune.example.com`. See [Public URL](#public-url) |
| `server.trusted_proxies` | list of addresses and CIDRs | empty, which trusts the header of no one | The addresses that the proxies in front of the control plane connect from. See [Trusted proxies](#trusted-proxies) |
| `server.database` | path or URL | `state/jobs.db` | A SQLite file, or a PostgreSQL URL that starts with `postgres://` or `postgresql://`. Back it up. See [Database](#database) |
| `server.factory` | path | `factory` | The [factory directory](factory.md). Its files replace the built-in files with the same path. If you set it, the directory must exist |
| `server.default_pipeline` | pipeline name | `default` | The pipeline of a job that names none. It cannot declare required [pipeline inputs](pipelines.md#pipeline-inputs), which are inputs with no `default:` |
| `server.run_timeout` | duration, `1s` or more | `60m` | The deadline of one run, when its pipeline sets none |
| `server.queue_timeout` | duration, `1s` or more | no limit | How long one run can wait for a runner before its job fails, when its pipeline sets no `queue_timeout`. See [Pipelines](pipelines.md) |
| `server.retention_days` | days, `1` to `3650` | `30` | How long a finished run keeps its activity. See [Retention](#retention) |
| `server.output_retention_days` | days, `1` to `3650` | `7` | How long a finished run keeps all of its output. See [Retention](#retention) |
| `server.checkpoint_retention_days` | days, `1` to `3650` | `7` | How long Tsune keeps the workspace checkpoints of jobs that ended or do not wait. See [Retention](#retention) |
| `server.tls_cert`, `server.tls_key` | path | none | Serve HTTPS, and mark the sign-in cookie Secure. Set both or neither |

### Sign-in settings

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `auth.github.enabled` | boolean | `false` | Turn on GitHub OAuth sign-in for people. It needs `GITHUB_OAUTH_CLIENT_ID` and `GITHUB_OAUTH_CLIENT_SECRET` in the environment |
| `auth.disable_token_signin` | boolean | `true` when `auth.github.enabled` is `true`, `false` otherwise | Turn off token sign-in at `IdentityService/SignIn`. When the control plane restarts with it on, the browser sessions that a token signed in stop working |
| `auth.allow_token_only_public` | boolean | `false` | Allow token-only sign-in when `public_url` is not loopback, or when `listen` is not loopback and `public_url` is not set. Use it on a private network that only your devices join |
| `auth.bootstrap_admin` | `github-id:<id>` | none | The first admin account, by GitHub user ID. `gh api users/<login> --jq .id` prints the ID. It does nothing after the first admin signs in |
| `auth.proxy.header` | header name | empty, which is off | The header in which the proxy in front names the person that it signed in, such as `X-Forwarded-Email`. See [Proxy sign-in](#proxy-sign-in) |
| `auth.proxy.match` | `github-id` or `email` | none, required with `auth.proxy.header` | What the header names a member by. See [Proxy sign-in](#proxy-sign-in) |

### Forge settings

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `github.handle` | login | the login of the token in `GH_TOKEN` or `GITHUB_TOKEN` | The account that Tsune works as. For a team, use an account for the bot alone. With a GitHub App it has no default, and runs commit as the app's bot account. See [The account](#the-account) |
| `github.repositories` | list of `owner/name` | none | The repositories that Tsune works on. Tsune works on no repository that nobody named. See [Projects](#projects) |
| `github.steward_retries` | integer, `0` to `5` | `2` | The default for a pipeline's `retry.checks_failed.retries`. See [PR Steward retries](#pr-steward-retries) |
| `github.review_bots` | list of logins | none | The review bots whose findings on a job's pull request start a fix run, such as `coderabbitai[bot]`. See [Review bots](#review-bots) |
| `github.app.id` | integer | none | The [GitHub App](github-app.md)'s App ID. It gives each run a short-lived token |
| `github.app.private_key_file` | path | none | The app's private key file. Keep it out of git |
| `github.app.private_key_command` | list: a program and its arguments | none | A command that prints the app's private key, in place of `private_key_file`. See [Read the key from a password manager](github-app.md#read-the-key-from-a-password-manager) |
| `forges` | list | none | Code hosts besides GitHub, such as a Forgejo server. See [Other forges](#other-forges) |

### Other forges

Each entry of `forges` is one code host. [Forgejo](forgejo.md) describes the setup.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `host` | host name | none, required | The forge's host. It cannot be `github.com`, which the `github` section configures |
| `kind` | `forgejo` | none, required | The software that the forge runs |
| `handle` | login | none, required | The bot account's login |
| `repositories` | list of `owner/name` | none | The repositories on this forge that Tsune works on |
| `api_url` | URL | `https://<host>/api/v1` | The forge's API root |
| `token_env` | variable name | none, required | The environment variable that holds the bot's access token |
| `review_bots` | list of logins | none | As `github.review_bots`, for this forge |
| `issues` | block | off | Start jobs from labelled issues. Its keys are like those of `github_issues`, and `repositories` must be a subset of the forge's own |

### Intake settings

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `github_issues.*` | block | off | Start jobs from labelled GitHub issues. `github_issues: {}` turns it on with the defaults. [GitHub Issues](github-issues.md#settings) describes every key |
| `github_issues.label` | label | `tsune` | The label that starts a job |
| `github_issues.in_progress_label` | label | none | A label on the issue while its job works. It must differ from `label` |
| `github_issues.repositories` | list of `owner/name` | every repository in `github.repositories` | The repositories to watch. Each must also be in `github.repositories` |
| `github_issues.pipeline` | pipeline name | `server.default_pipeline` | The pipeline of the jobs |
| `github_issues.poll_seconds` | seconds, at least `10` | `60` | How often Tsune reads the issues |
| `github_issues.max_jobs_per_hour` | integer | `10` | The most jobs that the issues can start in an hour |
| `github_issues.allowed_apps` | list of account IDs | none | The apps whose labels start jobs |
| `linear.*` | block | off | Start jobs from Linear issues. It is off unless `linear.projects` or `linear.teams` is set. [Linear](linear.md) describes every key |
| `linear.app_user_id` | Linear user ID | none, required | The Tsune app's Linear user. An issue assigned to it starts a job |
| `linear.allowed_users` | list of Linear user IDs | none, required | The people whose assignments start jobs |
| `linear.projects` | map of project to `owner/name` | none | The repository of each Linear project, by name or ID |
| `linear.teams` | map of team key to `owner/name` | none | The repository of each Linear team, such as `ENG`, for an issue whose project is not in `projects` |
| `linear.pipeline` | pipeline name | `server.default_pipeline` | The pipeline of the jobs |
| `linear.poll_interval` | duration, at least `10s` | `60s` | How often Tsune asks Linear for new assignments |
| `linear.max_jobs_per_hour` | integer | `20` | The most jobs that Linear can start in an hour |

### Project settings

Each key under `projects` is a repository that `github.repositories` or a forge's `repositories`
lists. A repository that an admin added on Settings → Projects takes the same four settings there.
Each setting applies on reload.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `auto_merge` | boolean | `false`, which is [observe mode](merging.md) | Let the control plane merge the project's low-risk pull requests. Steps see it as `TSUNE_AUTO_MERGE`. See [Auto-merge](#auto-merge) |
| `max_running_jobs` | integer, at least `1` | no cap | How many of the project's jobs run at once. See [Project cap](#project-cap) |
| `daily_budget` | `tokens`, `usd` or both | no daily budget | What the project's runs can spend in a UTC day. A run that would start past it fails its job as over budget. See [daily budgets](budgets.md#daily-budgets) |
| `home` | `owner/name` | none | The project's [home repository](home-repository.md) |

### Notification and telemetry settings

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `notify.webhook` | HTTP or HTTPS URL | none | The URL that gets one JSON `POST` when a job needs a person. It must not hold a user name or password. See [Webhook posts](#webhook-posts) |
| `telemetry.otlp_endpoint` | URL | empty, which is off | The base URL of an OTLP/HTTP collector, such as `http://localhost:4318`. It must not hold a user name or password. It turns each job into one [OpenTelemetry trace](monitoring.md#turn-on-job-traces) |
| `telemetry.metrics_listen` | host and port | empty, which is off | An address of its own, such as `127.0.0.1:9464`, on which every control plane process serves its [metrics](monitoring.md#metrics) at `GET /metrics`. It must differ from `listen` |

### Environment variables

The control plane process reads these variables when it starts. A change to one needs a restart.
A variable that overrides a setting wins over `config.yaml`.

| Variable | Overrides | What it holds |
| --- | --- | --- |
| `TSUNE_LISTEN` | `server.listen` | The address |
| `TSUNE_GITHUB_HANDLE` | `github.handle` | The login of the account that Tsune works as |
| `TSUNE_PUBLIC_URL` | `server.public_url` | The base URL |
| `TSUNE_TRUSTED_PROXIES` | `server.trusted_proxies` | A comma-separated list |
| `DATABASE_URL` | `server.database` | A PostgreSQL URL or a SQLite file path |
| `TSUNE_GITHUB_SIGNIN` | `auth.github.enabled` | `true` or `false` |
| `TSUNE_ALLOW_TOKEN_ONLY_PUBLIC` | `auth.allow_token_only_public` | `true` or `false` |
| `TSUNE_BOOTSTRAP_ADMIN` | `auth.bootstrap_admin` | `github-id:<id>` |
| `TSUNE_PROXY_HEADER` | `auth.proxy.header` | A header name |
| `TSUNE_PROXY_MATCH` | `auth.proxy.match` | `github-id` or `email` |
| `TSUNE_PROXY_SECRET` | none | The secret that the proxy sends, at least 32 characters |
| `NOTIFY_WEBHOOK_URL` | `notify.webhook` | The webhook URL |
| `GH_TOKEN` | none | The GitHub token, when `github.app` is not set. Without it, Tsune uses `GITHUB_TOKEN`. A `GH_TOKEN` that holds only spaces counts as no token |
| `GITHUB_OAUTH_CLIENT_ID`, `GITHUB_OAUTH_CLIENT_SECRET` | none | The OAuth app for GitHub sign-in |
| `TSUNE_METRICS_TOKEN` | none | The bearer token that a metrics scraper sends |
| `LINEAR_CLIENT_ID`, `LINEAR_CLIENT_SECRET`, `LINEAR_API_TOKEN` | none | The Linear app's credentials, or a fixed access token |
| `OTEL_EXPORTER_OTLP_HEADERS` | none | The headers for the trace collector, such as an API key. See [Monitoring](monitoring.md#turn-on-job-traces) |
| The variable that a forge's `token_env` names | none | That forge's bot token |

### Settings that need a restart

A reload does not apply these settings. When one of them differs, `tsune reload` names it and
leaves it as it was:

- `server.listen`
- `server.public_url`
- `server.trusted_proxies`
- `server.database`
- `server.tls_cert`
- `server.tls_key`
- `auth.*`
- `notify.webhook`
- `telemetry.otlp_endpoint`
- `telemetry.metrics_listen`

A change to one of the [environment variables](#environment-variables) of the control plane process
also needs a restart.

## Runner: runner.yaml

[Runners](runners.md) describes each type of runner.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `control_plane` | HTTP or HTTPS URL | `http://127.0.0.1:7331` | The control plane's address. See [which hosts work](runners.md#the-address-of-the-control-plane) |
| `token_file` | path | `state/runner.token` | A file that holds this runner's token. `tsune init` writes the token there. Outside `state/`, git shows the file unless a `.gitignore` hides it |
| `data_directory` | path | `state/runner` | The workspaces and activity, which the runner removes after each run. Each local runner needs a directory of its own, and refuses to start on one that another runner uses |
| `slots` | integer, more than zero | `1` | How many runs at once |
| `labels` | list of labels | none | The labels that this runner advertises, such as `macos` or `gpu`. See [Targeting hosts with labels](runners.md#target-hosts-with-labels) |
| `credentials` | list | none | Keys that the runner keeps from its steps, each with a `name`, the `hosts` that can receive it and an optional `file`. Steps see a placeholder. On Kubernetes, each names a key of the Secret and has no `file`. See [Keep keys out of steps](credentials.md#keep-keys-out-of-steps) |
| `env` | list of variable names | none | Variables that the runner passes from its environment to every step, which can read them. On Kubernetes, each names a key of the Secret. See [Runners](runners.md#reference) |
| `acp` | list of program names | none | The programs that speak the Agent Client Protocol that this runner offers, such as `[opencode, gemini]`. Each is a plain name that the runner finds on `PATH`, or in the image of a Docker runner. Not allowed with `kubernetes` or `docker.harnesses`. See [Which jobs a runner takes](runners.md#which-jobs-a-runner-takes) |
| `login` | boolean | `false` | `true` lets steps use the logins on this machine. Local runners only. See [Login mode](#login-mode) |
| `login.copy` | list of paths | none | A block form, `login: {copy: [.claude/skills]}`, that also copies these paths below the user's home into a sandboxed run's private home. It copies contents only, never a symbolic link. An error without `sandbox.enabled`, and for a path that contains a [protected path](sandbox.md#protected-paths) or is in one |
| `sandbox.enabled` | boolean | `false` | Run every step of a local runner in a sandbox: Seatbelt on macOS, bubblewrap on Linux. macOS and Linux only. Not allowed with `docker` or `kubernetes`. See [Sandboxing local runs](sandbox.md) |
| `sandbox.read` | list of paths | none | More paths that sandboxed steps can read. It accepts `~` and paths relative to `runner.yaml`. A [protected path](sandbox.md#protected-paths) stays closed, and the runner prints a warning |
| `sandbox.write` | list of paths | none | More paths that sandboxed steps can read and write. Every run shares them. A path that contains a [protected path](sandbox.md#protected-paths) or is in one is an error. So is one around or in [the factory or the `tsune` program](sandbox.md#paths-that-a-step-can-read-but-not-write) |
| `sandbox.deny` | list of paths | none | More [protected paths](sandbox.md#protected-paths), which no sandboxed step can read or write. The runner protects its own files without an entry. It prints a warning for a path that does not exist |
| `sandbox.reach` | list of `host:port` | none | The private addresses that the runner's proxy opens to sandboxed steps, such as `[forge.home:3000, localhost:11434]`. Each entry opens one host at one port. An entry for the address in `control_plane` is an error. A step can still connect without the proxy. See [Let steps reach a private address](sandbox.md#let-steps-reach-a-private-address) |
| `step_users` | list of OS users | none, which runs steps as the runner's own user | The OS users that a local runner starts steps as, such as `[tsune-step-1, tsune-step-2]`. See [Step users](#step-users) |
| `warm_workspaces` | boolean | `false`, for the storage it takes | Keep each project's [warm workspace](warm-workspaces.md), so that the project's runs start from a copy of what its setup left. It is in `data_directory/warm/`. Not allowed with `kubernetes` |
| `docker.*` | block | none | Make this a hardened Docker container runner. See [Docker settings](#docker-settings) |
| `kubernetes.*` | block | none | Make this a Kubernetes runner. See [Kubernetes settings](#kubernetes-settings) |

A runner can have `docker` or `kubernetes`, not both.

A runner with no `credentials`, no `env` and no `login` starts, and warns that its agents have no way to
sign in. Tsune uses no key that you only exported.

### Docker settings

[Docker runner](runners.md#add-a-docker-runner) describes this runner.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `docker.image` | image | none, required | The image that each run starts from |
| `docker.runtime` | runtime name | Docker's own, `runc` | The OCI runtime. Set `runsc` for gVisor |
| `docker.network` | network name | none, which reaches what the host reaches | The Docker network of the containers. See [Network](runners.md#network) |
| `docker.allowed_hosts` | list of host names | none | The only hosts that steps can reach through the runner's proxy, besides the forge's and the credentials' hosts. See [Network](runners.md#network) |
| `docker.memory` | size, such as `4g` or `512m` | `4g` | The memory limit of a container |
| `docker.cpus` | number | `2` | The CPU limit of a container |
| `docker.pids_limit` | integer | `512` | The process limit of a container |
| `docker.env` | list of variable names | none | More variables for steps, which can read them |
| `docker.harnesses` | list of harnesses | found in the image | The harnesses that the runner offers, such as `[claude, codex, "acp:opencode"]` |

### Kubernetes settings

[Kubernetes runner](runners.md#add-a-kubernetes-runner) describes this runner.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `kubernetes.context` | context name | none, required | The kubeconfig context |
| `kubernetes.kubeconfig` | path | the one `kubectl` uses | The kubeconfig file |
| `kubernetes.namespace` | namespace | none, required | The namespace of the runs |
| `kubernetes.image` | image pinned by `sha256` digest | none, required | The image of each run |
| `kubernetes.secret` | Secret name | none, required | The one Secret that holds the keys of `credentials` and `env` |
| `kubernetes.proxy_url` | `http://<host>:3128` | none, required | The egress proxy |
| `kubernetes.allowed_hosts` | list of host names | none | More hosts that steps can reach |
| `kubernetes.volume_size` | a number and `Gi` or `Mi` | `2Gi` | The most that each volume of a run holds, such as its workspace or its home. Each container asks its node for twice this and 4 GiB of ephemeral storage |

## How it works

### Listen address

On loopback, the control plane answers 421 to a request whose Host is not `localhost`,
`127.0.0.1`, `[::1]` or the host of `public_url`. This blocks DNS rebinding. On any other address, the
control plane needs `public_url` or `auth.allow_token_only_public`, or it refuses to start. With
`public_url`, commands and runners must use [a host that works](runners.md#the-address-of-the-control-plane).

For a wildcard, such as `0.0.0.0` or `[::]`, the control plane also needs `127.0.0.1` on the same port.
The commands on the machine use that address. If another program has it, the start fails. Stop
that program, or choose another port.

### Public URL

Tsune uses `public_url` for the GitHub OAuth callbacks, the invite links and the job links in
webhook posts (`<public_url>/#/jobs/<id>`). Any address but loopback must be `https://`. It then
needs GitHub sign-in or `auth.allow_token_only_public`, or the control plane refuses to start.
[Reach Tsune from another device](remote-access.md) and [Security](../SECURITY.md#trust-model)
say more.

### Trusted proxies

The sign-in limit and the audit log count a request by the address that sent it. When that address
is in `server.trusted_proxies`, they read `X-Forwarded-For` from the right. They pass over each
entry that is in the list, and count the request as the first entry that is not.

Anything that connects from a trusted address can name any address. Do not list an address that
code you do not trust connects from. Agent steps in the same container or on the same machine are
such code ([Trust only your proxy](remote-access.md#trust-only-your-proxy)).

- The control plane warns at start about an entry that holds an address of its own machine,
  loopback included.
- It also warns about a range wider than one address.
- It refuses a public range wider than /16 for IPv4 or /32 for IPv6.
- It reads an IPv4 range written as IPv6 as IPv4. The same goes for a range written by NAT64 in
  `64:ff9b::/96` or `64:ff9b:1::/48`.

### Database

A PostgreSQL host on the network needs `sslmode=verify-full` or `verify-ca`. A Unix socket or a
loopback address does not. Each job runs as a
[DBOS Transact](adr/0013-durable-execution-with-dbos.md) workflow. DBOS keeps its tables in the
same database: in the SQLite file, or in the `dbos` schema on PostgreSQL.

### Retention

The control plane leader applies retention every hour. A job that is `working`, `waiting` or
`pr_ready`, or that has a queued or running run, keeps everything.
[ADR 0012](adr/0012-retention-by-kind-of-data.md) has the reasons.

- **Activity**: after `retention_days`, Tsune deletes a finished run's activity events, saved
  patch and progress. Tsune keeps the jobs, their event logs, the runs and the steps.
- **Output**: after `output_retention_days`, each step of a finished run keeps only the last
  16 KiB of its output. A line before it says how much Tsune dropped, and the job page shows
  that line. The setting has no effect unless it is shorter than `retention_days`, which deletes
  the output with the rest of the run's activity.
- **Checkpoints**: after `checkpoint_retention_days`, Tsune deletes the workspace checkpoints of a
  job that ended or does not wait. It removes a superseded checkpoint at once when a job finishes,
  is cancelled, or has a newer run that succeeds. It never removes the checkpoint of an active
  `waiting` gate or of an active job that can resume.

### Proxy sign-in

With `auth.proxy.header`, the control plane signs in the member that the header names, on each
request. It does so only on a request that carries `TSUNE_PROXY_SECRET` in a
`Tsune-Proxy-Secret` header. When `server.trusted_proxies` lists any address, the request must
also come from one of them. Leave `server.trusted_proxies` empty for a proxy on Tsune's own
machine. The control plane refuses to start without the secret.

`auth.proxy.match` says what the header holds:

- `github-id`: the member's GitHub user ID.
- `email`: the primary email of the member's GitHub account when they last signed in with GitHub.

The control plane refuses `github-id` with a header that holds a login, such as
`X-Forwarded-User`. A person can rename their login to another member's user ID.
[Sign people in at the proxy](remote-access.md#sign-people-in-at-the-proxy) describes the setup.

### The account

`github.handle` names the account that Tsune works as. The variable `TSUNE_GITHUB_HANDLE` wins over it, which
helps a container that has no file yet. If no setting names one, `tsune start` asks GitHub
for the login of the token in `GH_TOKEN` or `GITHUB_TOKEN`. `GH_TOKEN` wins when both are
set. With neither, it asks for the login of the GitHub CLI, if you said yes to that. `tsune reload` keeps
that login until `github.handle` names another account.

Each start prints the account and what names it:

```text
tsune: works on GitHub as octo, the account of the token in GH_TOKEN
tsune: works on GitHub as octo, the account of your login of the GitHub CLI
tsune: works on GitHub as tsune-bot, the account that github.handle names
```

If a setting names the account, Tsune also starts with no token and no `github.app`. Then each request to GitHub
fails, unless you said yes to [the login of the GitHub CLI](credentials.md#the-login-of-the-github-cli).

Tsune does not compare the account with the login of the token. Check this line, because commits and comments
get the name of the account.

`tsune start` stops when it cannot know the account:

- No variable holds a token, and Tsune may not use
  [the login of the GitHub CLI](credentials.md#the-login-of-the-github-cli). To pass a token, run
  `GH_TOKEN=$(gh auth token) tsune start`. A blank `GH_TOKEN` also counts as no token, because the GitHub
  CLI then does not read `GITHUB_TOKEN`.
- GitHub refuses the token, or does not answer.
- `github.handle` or `TSUNE_GITHUB_HANDLE` is not a login, such as a name with a space. `tsune reload` refuses
  it too.
- `github.app` is set. The app is another account than the token, so set `github.handle` or
  `TSUNE_GITHUB_HANDLE`.

### Projects

You can also add a repository with [`tsune project add`](commands.md#connect-a-repository) or on
Settings → Projects, with no restart. A file-backed automation
names repositories that `github.repositories` lists. A UI-managed automation, `linear.projects`
and `linear.teams` can also use repositories that an admin added in one of these two ways.

### PR Steward retries

`github.steward_retries` is how many automatic PR Steward retries a job gets. A retry starts when
the job's open pull request fails CI or has a merge conflict (`DIRTY` or a conflicting branch
update). `0` turns PR
Steward off for the pipelines that do not set their own value. PR Steward never runs if a person
pushed commits after the review. [Retries](pipelines.md#retries) describes the pipeline setting.

### Review bots

Write each login of `review_bots` as GitHub shows it, with no wildcard. Tsune refuses its own
account. `retry.review_requested` limits the runs that the bots start.
[Review comments and commands](pr-steward.md#review-comments) describes them.

### Auto-merge

With `auto_merge: true`, the control plane merges a low-risk pull request of the project. Checks
must pass, `review` must accept the change, and `merge-gate` must approve it as `low` risk.
Medium-risk and high-risk pull requests stay open for a person. In observe mode, `merge-gate`
comments its verdict and a person merges every pull request of the project. [Merging](merging.md)
describes the gate.

### Project cap

The project cap keeps a burst of work for one project from taking every runner slot. A job past
the project's `max_running_jobs` stays queued. A runner takes it when one of the project's jobs
stops. Tsune cancels and refuses nothing. The job page and its preview on Jobs say when a job
waits for its project's cap.

A job holds its place from when a runner takes its run until it stops working or waiting at a
gate. Its retries, its resume after a gate and its merge gate run never wait for a place. A job
that waits more than an hour for a [usage limit](pipelines.md#usage-limits) to reset gives its
place up. It takes a place again when a runner takes its next run.

### Webhook posts

The control plane posts to `notify.webhook` when a job pauses at an approval gate (`waiting`),
needs a person on a pull request, or fails. The post has these fields:

- `text`: a Slack-compatible message. Tsune escapes `&`, `<` and `>`, so a title cannot mention
  a channel or make a link.
- `job_id`, `title`, `repo`, `state` and `created_by`.
- `url`, when `server.public_url` is set.

Tsune follows no redirect to another address. So `notify.webhook` must be the final address, such as the one
with `https`. If the receiver answers a post with 301, 302 or 303, Tsune sends that post only once, because the
receiver possibly took it.

A gate alert includes the pipeline's static `gate.message` and the job URL. Tsune never sends
`gate.details`, prompts or agent output.

### Login mode

With `login: true` and no `sandbox.enabled`, steps get the real `HOME`, `USER` and `LOGNAME`.
With `sandbox.enabled`, steps keep a private home. The runner copies the Codex and Pi login files
into it, and never copies anything back. [Login mode](credentials.md#login-mode) describes it.

### Step users

Each run that goes at the same time gets one of the `step_users`. Its steps, and the git that the
runner runs on its workspace, run as that user. The runner kills every process of a run's user
before the run starts and after it ends.

- The list needs at least as many users as `slots`, each with a UID of its own.
- Step users work on Linux only, and the runner must run as root.
- They are not allowed with `login`, `docker` or `kubernetes`.

[Running steps as another user](sandbox.md#run-steps-as-another-user) describes the setup.

### How a reload applies

Runs that are queued or running keep the factory and run settings that they were queued with.
They keep them across a control plane restart and on another replica. Runs queued after the reload
use the new configuration and factory. A job that is `working` but has no run yet when the reload
lands counts as queued after it, so it takes the new factory. Forges are the exception: they are
credentials, so every run uses the live ones.

### How a command finds the control plane

The [terminal interface](commands.md#the-terminal-interface) and each command with `--url` read no setting
and no database to reach the control plane. Each one takes the first value that it finds:

| Value | Order |
| --- | --- |
| Address | `--url`, `TSUNE_URL`, then `state/control-plane.json` beside `config.yaml` |
| Token | `--token`, `TSUNE_TOKEN`, then `state/commands.token` beside `config.yaml` |

The control plane writes its address to `state/control-plane.json` when it starts, and holds a lock on
the file while it runs. A command uses the address only while a control plane holds the lock. The file
stays after a stop or a crash, and then the command says that no control plane runs there.

With SQLite, `tsune start` makes [the token in that folder](people.md#the-token-for-the-commands-on-this-machine).
A command sends it only to the address in `control-plane.json`, and only when that is a loopback address.
The scheme, the IP address and the port must be the same, so `localhost` does not count. For any other
address, give both the address and a token: `--url` and `--token`, or `TSUNE_URL` and `TSUNE_TOKEN`. An
example is a tunnel to another machine.

With PostgreSQL there is no token file, unless you name one with
[`--commands-token-file`](people.md#a-token-file-with-postgresql). The commands look only in
`state/commands.token` beside `config.yaml`. For a file elsewhere, set `TSUNE_TOKEN` to the token in it, or to
one from `tsune token create`.

Three cases need care:

- If two control planes start from one folder, a command finds only the last one that started. Give each
  one a folder of its own.
- If two machines or containers share the folder, the address in it can belong to the other one. Give
  the address and a token there.
- If the file system does not support locks, such as some network file systems, a command finds no
  control plane, and `tsune start` makes no token. `tsune start` prints a warning. Move the configuration
  directory to a local disk, or give the address and a token.

## Limits

- A control plane that runs as processes of separate roles
  ([ADR 0016](adr/0016-control-plane-roles.md)) refuses a reload from either. A reload would reach
  only the process that answers. Restart the processes to apply a change.
- A reload does not apply the [settings that need a restart](#settings-that-need-a-restart).
