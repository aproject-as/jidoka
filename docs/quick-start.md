# Quick start

Run the control plane and one local runner on your machine, and give Tsune its first job. The
result is a pull request in your repository.

To build from source instead, see [Set up and contribute](dev/setup.md). To keep agents away from your home
folder and logins, run both in one container instead, as [Docker](docker.md) says.

You need these:

- Git
- the GitHub CLI, signed in with `gh auth login`
- a supported coding agent CLI on your `PATH`: `claude`, `codex`, `pi` or `agy`

## Install Tsune

> **Note:** No release of Tsune exists yet, so the install script cannot install one.

Until the first release, build Tsune from source, as
[Set up and contribute](dev/setup.md#build-and-run-tsune) says.

Install the latest stable release for Linux or macOS (`amd64` or `arm64`):

```sh
curl -fsSL https://raw.githubusercontent.com/LeonBerner/tsune/main/install.sh | sh
```

[Install](../README.md#install) in the README says how to check a download and how to upgrade.

## Run your first job

1. Give the GitHub CLI the `workflow` scope, and run `tsune init`. It writes Tsune's configuration
   to `~/.tsune`. Replace `owner/name` with a repository that you control.

   ```sh
   gh auth refresh -s workflow
   tsune init --repo owner/name --handle "$(gh api user --jq .login)" --login
   ```

   `tsune init` writes the files in [What `tsune init` writes](#what-tsune-init-writes).
2. If you want a history of the files, run `git init` in `~/.tsune`, and commit them. Each later
   command finds `~/.tsune` by itself, whatever directory you are in.
3. Create an operator token and print it. You use it to sign in to the web app, and as `$TOKEN`
   in the shell.

   ```sh
   TOKEN=$(tsune token create "$USER")
   echo "$TOKEN"
   ```

4. Start the control plane in one terminal. It prints its URL, `http://127.0.0.1:7331`.

   ```sh
   GH_TOKEN=$(gh auth token) tsune start
   ```

5. Start the local runner in another terminal. It logs the harnesses that it found on `PATH`.

   ```sh
   GH_TOKEN=$(gh auth token) tsune runner start
   ```

6. In another terminal, start a job. The agent does the work, opens a pull request, and merges it
   once its checks pass:

   ```sh
   tsune job start --repo owner/name "Fix the toast position"
   ```

7. See how the job stands, with the command that the answer names:

   ```sh
   tsune job show <job>
   ```

To see in the terminal if a server runs, use `tsune` with no command. It says to which server it is
connected, and `q` ends it. This [terminal interface](commands.md#the-terminal-interface) shows no jobs yet.

To work in the web app, open `http://127.0.0.1:7331`, paste the token to sign in, and select
**New job**. To connect another repository, use `tsune project add owner/name`.
[Commands](commands.md#start-a-job) has each way to give a prompt.

To start the same job with `curl`, call the [run API](run-api.md):

```sh
curl -sS -X POST http://127.0.0.1:7331/api/tsune.v1.JobService/CreateJob \
  -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"key":"fix-1","repository":"owner/name","prompt":"Fix the toast position"}'
```

## Next steps

- **A team.** The pull request comes from whoever owns `GH_TOKEN`. For a team, use a
  [GitHub App](github-app.md) instead. Each run then gets a token for its own repository that
  lasts an hour, and no runner holds a GitHub token.
- **Forgejo.** To work on repositories on a Forgejo server, such as Codeberg, see
  [Forgejo](forgejo.md).
- **Issues.** To start jobs by labeling GitHub issues, follow the
  [GitHub Issues guide](github-issues.md#set-it-up). To start jobs by assigning Linear issues
  to Tsune, follow the [Linear setup guide](linear.md#set-it-up).

## What `tsune init` writes

`tsune init` writes these files to `~/.tsune`, or to the directory that you name:

```text
.gitignore           the rule that hides state/
config.yaml          the control plane
runner.yaml          a local runner
```

The default pipeline, its agents, its prompts and its scripts are built into the `tsune` program, so
an update of Tsune updates them too. `tsune setup show` lists them. To change one, or to add a
pipeline of your own, make a `factory/` directory, as [Factory](factory.md#change-a-built-in-file)
says.

It also creates `state/`, which holds the database and a token for the local runner. Git does not see
what is in it, because `tsune init` adds `/state/` to `.gitignore`, and `state/` has a `.gitignore` of
its own. If you named a directory, pass its `config.yaml` or `runner.yaml` to each command with
`--config`.

| Flag | What it does |
| --- | --- |
| `--login` | Sets `credentials: []` and `login: true` in `runner.yaml`, so that steps reuse the CLI logins in your real home directory. See [Login mode](credentials.md#login-mode) |
| `--sandbox` | Sets `sandbox.enabled: true` in `runner.yaml`. Each step then runs in Seatbelt on macOS or bubblewrap on Linux, and can write only its own run. See [Sandbox](sandbox.md) |
| No flags | Writes starter templates, where you set `github.repositories` and `credentials` by hand. See [Credentials](credentials.md) |

- **Logins in the sandbox.** With `--login` and the sandbox, steps get a private home that holds a
  copy of your Codex and Pi logins. Claude Code then needs `CLAUDE_CODE_OAUTH_TOKEN`, from
  `claude setup-token`, in `credentials`.
- **API keys.** To use API keys such as `ANTHROPIC_API_KEY` or `OPENAI_API_KEY` instead of logins,
  leave out `--login`. List each key with its hosts under `credentials:` in `runner.yaml`, which
  starts with `ANTHROPIC_API_KEY`. Export the keys where the runner starts. Steps never hold the
  keys, because the runner fills them in on the way to those hosts.
- **Other harnesses.** The built-in agents use `claude`. To run `codex`, `pi` or `agy`, or to mix
  harnesses across steps, copy each agent that you want to change with `tsune setup eject`, such as
  `tsune setup eject agents/implement.md`. Set `harness` in the copy, and put that CLI on `PATH`. When
  `claude-agent-acp` is on `PATH`, Claude Code runs through the Agent Client Protocol. See
  [Agents](agents-and-skills.md).
- **Workflow changes.** The `workflow` scope lets jobs push changes to `.github/workflows/`.
  Tsune holds each of those changes until a person [allows it](push-guard.md).
