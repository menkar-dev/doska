**English** · [Русский](runner.ru.md)

# doska-runner: agents on your computer

A person presses **Launch** on an issue, `doska-runner` starts the agent on your computer in its own copy of the repository and
reports back. The program connects to the board itself, so no port is open to the network.

## Setup

You need git, Go 1.25+ and [Claude Code](https://claude.com/claude-code) 2.1.325 or newer, signed in. On Windows it has to be
`claude.exe` from the native installer: `.cmd` and `.bat` files are refused.

1. On the board set [`TASKBOARD_ISSUE_SECRET`](setup.md#agent-tokens) and give an agent account a role in the project.
2. In the browser: project settings → **Agent launch** → turn it on, create a runner, copy its token. It is shown once.
3. On the computer:

   ```bash
   go install github.com/menkar-dev/doska/cmd/doska-runner@latest   # into $(go env GOPATH)/bin
   doska-runner login                    # the address, the runner token and a personal token for your own sessions
   doska-runner add demo ~/work/demo     # project key on the board and its repository
   doska-runner status                   # everything should say ok
   doska-runner run
   ```

4. Read [what an issue can make the agent do](#what-an-issue-can-make-the-agent-do), then press **Launch**.

| Command | What it does |
|---|---|
| `doska-runner logs TSK-12` | what the agent printed; without a key, the log of the program |
| `doska-runner install` / `remove` | start at sign-in, or stop doing so. On Linux without a desktop session also `loginctl enable-linger` |
| `doska-runner stop` | ends the program and its agents |
| `doska-runner connect` | prints the commands that connect your own Claude Code through the bridge. It shows a secret: whoever has it can act as that account |
| `doska-runner logout` | deletes the tokens and that secret |

If the board moves, run `login` with the new address. After a restore from a backup the board revokes runner tokens: create a new
one.

## Who can launch

Only a person signed in to the browser: the `owner` account once it has a password, or an administrator it has chosen in **Agent
launch**. MCP, REST with a token, imports, commands and bulk edits start nothing. Choosing an agent as the assignee of an open,
unblocked issue launches too.

An issue has one active launch. A launch nobody took in 24 hours is stopped. The project sets how many run at once, 1 to 20, 1 by
default. The state "no contact" means that the runner has been silent for 90 seconds; it picks the launch up again if the place is free.

## settings.json

Only what this file names can be started; the board never sends a command or a path. It is read before every launch. `status`
prints its folder.

```json
{
  "max_agents": 2,
  "timeout_minutes": 120,
  "projects": {"demo": {"repo": "C:/work/demo", "base": "main"}},
  "roles": {"*": {"command": ["claude", "-p", "Work on issue {issue} …", "--restricted", "…"]}}
}
```

| Field | Meaning |
|---|---|
| `max_agents` | agents at a time, 1 to 20 |
| `timeout_minutes` | how long one agent may work |
| `bridge_port` | port of the bridge, 8797 by default. Restart after a change |
| `check` | a command before each launch, as a list; exit code 0 allows it. It gets `DOSKA_ISSUE`, `DOSKA_PROJECT`, `DOSKA_ROLE` |
| `worktrees` | where to put working copies. For "Filename too long" choose a short path |
| `projects.KEY.repo`, `base` | full path of the repository; where new branches start |
| `projects.KEY.roles` | commands for this repository; they win over the common `roles` |
| `projects.KEY.agent_git` | `true`: git inside the agent works with any repository. Opens the computer |
| `projects.KEY.git_hooks` | `true`: git inside the agent runs hooks. Opens the computer |
| `projects.KEY.git_remotes` | `true`: the agent can push any branch and send the code anywhere with your keys |
| `roles.ROLE.command` | program and arguments, started without a shell; `*` is any other role. `{issue}` is the only substitution |
| `roles.ROLE.env` | extra environment variables |
| `roles.ROLE.pass_env` | names of your own variables to pass. The agent can read them and write them to the board |

Your other variables do not get to the agent. It also gets `DOSKA_AGENT`, the name that signs its writes.

## What an issue can make the agent do

Treat the text of an issue as written by a stranger. With the sample command it can make the agent:

- change any file of the worktree, which is then committed to the branch. Read the branch and `.lfsconfig` before you run, build,
  merge or push it;
- read and change the issues of the same project, as far as its role allows;
- write to the board everything in the worktree, with any key in the repository. Files decrypted by git-crypt are plain text there;
- spend your Claude limits, up to `--max-turns` and `timeout_minutes`.

It cannot run commands, use the network or leave the worktree. The flags `--tools`, `--restricted`, `--strict-mcp-config`,
`--allowedTools` and `--permission-mode dontAsk` of the sample hold that; these are checks of Claude Code, and a mistake in them is
possible. Run `git config --global safe.bareRepository explicit` once, so that git ignores a repository hidden in someone's branch.

### What opens the computer up

After any of these an issue can run any command on this computer as you:

- tests: `doska-runner add -test "go test ./..." demo ~/work/demo`. The agent writes the code that they run. `-test` can be
  repeated; `add -no-test demo ~/work/demo` takes it back;
- a wider shell list, `--permission-mode acceptEdits`, or git in `--allowedTools`;
- `agent_git` or `git_hooks`;
- removing `--restricted`, or `--dangerously-skip-permissions`.

Do this only where you trust everyone who writes to the board. Otherwise use a separate system account, a container or a virtual
machine without your keys.

## The bridge

Agents reach the board through `http://127.0.0.1:8797/mcp` with a local secret, and the program puts the token of the board in its
place. An agent never sees a token of the board. A launched agent acts with the rights of its account, in the project of the issue
only and until the launch ends.

| What the agent is told | What to do |
|---|---|
| `Not sent` | repeat when the connection is back |
| `No answer … changes nothing` | a read failed; repeat it |
| `UNKNOWN whether it was done` | a write may have been done: read the issue first |

## The code and failures

Each launch gets a git worktree and a branch, `agent/TSK-12-7`. Afterwards the program commits everything except ignored files and
removes the worktree. It never merges, pushes or deploys. What cannot be committed (a nested repository, more than 300 MB or 20,000
files, another branch, a git filter other than LFS) stays in the folder and the issue says so: see `git worktree list`, remove with
`git worktree remove FOLDER`. Do not run git in a folder with a nested repository.

- **Stop**, or the end of the time, ends the agent with its processes; a file may be left half-written. On macOS a process that
  detached itself may survive.
- Without a connection or after sleep the agent goes on and the program reconnects. If the launch was given up or taken by someone
  else meanwhile, the agent is ended.
- When the program ends, its agents end too and the launch fails.
- If the keyring is locked, unlock it or use `login -file`.

## Security

- `https` with a verified certificate; plain `http` only to this computer.
- Tokens are in the system store, or with `login -file` in the file `credential` that only you can read. An agent that can run
  programs runs as you and can read them: use another account or a container.
- A lost computer: revoke the runner in the project settings.

## Protocol

For a runner of your own. Header `Authorization: Bearer dsr_…`; the token opens only `/api/v1/runner/`.

| Request | What it does |
|---|---|
| `GET /stream` | server-sent events `hello`, `wake`, `ping` (every 15 s), `bye`. On `wake` read the runs; after 45 s of silence reconnect. Turn proxy buffering off for it |
| `GET /runs` | runs to take and your own active ones (`mine`) |
| `POST /runs/{id}/claim` | `{"claim": "random string, 16–128 characters"}`. Save it before the request; the calls below need it too |
| `POST /runs/{id}/token` | the agent's token for `/mcp` |
| `POST /runs/{id}/heartbeat` | every 30 s, with `"running": true`. If `state` is `stopping`, end the agent |
| `POST /runs/{id}/finish` | `"outcome"`: `done`, `failed` or `stopped`; optional `"reason"` |
| `POST /runs/{id}/defer` | `{"reason": "…"}` without a claim: the run keeps waiting |

`401`, `404` and `409` for a run in progress mean "end the agent". After a network error, `429` or `5xx` repeat with a pause and let the
agent work. Other `4xx` are mistakes of the runner: show them to the person.
