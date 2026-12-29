**English** · [Русский](runner.ru.md)

# doska-runner: agents on your computer

The board can stand on a server while the agents work on your computer. `doska-runner` is the program in between: a
person presses **Launch** on an issue, the program starts the agent in a separate copy of the repository and reports
back. It connects to the board itself, so no port is open to the network. Agents on the computer reach the board through
it ([the bridge](#the-bridge)): it listens on `127.0.0.1` only.

How the two talk to each other: [agent-launch.md](agent-launch.md).

## From an empty computer to the first launch

You need git, [Claude Code](https://claude.com/claude-code) 2.1.325 or newer, signed in (`doska-runner status` checks the version), and Go 1.25+ to build the program. On
Windows Claude Code has to be `claude.exe` from its native installer: the npm package gives `claude.cmd`, and the program refuses
batch files, because they need a shell.

1. **Install.** One file without dependencies, for Windows, macOS and Linux:

   ```bash
   go install github.com/menkar-dev/doska/cmd/doska-runner@latest
   ```

   It appears in `$(go env GOPATH)/bin`. From a clone: `go build -o doska-runner ./cmd/doska-runner`.

2. **On the board**: an agent account with a role in the project (Settings → the project → Access), and
   `TASKBOARD_ISSUE_SECRET` set for the board ([setup.md](setup.md#agent-tokens)): the launched agent works with a token the
   board issues for that launch. For your own Claude Code sessions also make a personal token of an agent account.

3. **On the board, a runner**: in the browser as the owner (the `owner` account needs a password) or an administrator the owner
   allowed to launch: project settings → **Agent launch** → turn it on, create a runner, copy its token. It is shown once.

4. **On the computer:**

   ```bash
   doska-runner login                    # asks for the address, the token of the runner and a token for your own sessions
   doska-runner add demo ~/work/demo     # key of the project on the board, its git repository
   doska-runner status                   # everything should say ok
   doska-runner run
   ```

   `add` creates `settings.json` with a sample command. Before the first launch read
   [what an issue can make the agent do](#what-an-issue-can-make-the-agent-do).

5. **Press Launch** on an issue. The issue shows the state; `doska-runner logs TSK-12` shows what the agent printed.

To work without an open window: `doska-runner install`. It starts after sign-in and needs no administrator rights: a systemd
user unit on Linux, a launchd agent on macOS, the user's Run entry on Windows. `doska-runner remove` undoes it. On Linux
without a desktop session also run `loginctl enable-linger`.

## settings.json

Only what this file names can be started. The board sends an issue key, a project key, a role and an agent name, never
a command or a path. The file is read again before every launch, no restart is needed. `doska-runner status` prints its folder.

```json
{
  "max_agents": 2,
  "timeout_minutes": 120,
  "check": ["C:/tools/quota.exe", "{issue}"],
  "projects": {
    "demo": {"repo": "C:/work/demo", "base": "main"}
  },
  "roles": {
    "dev": {"command": ["claude", "-p", "Work on issue {issue} …", "--restricted", "…"]},
    "*": {"command": ["claude", "-p", "Review issue {issue} …", "--restricted", "…"]}
  }
}
```

| Field | Meaning |
|---|---|
| `max_agents` | agents at a time on this computer, 1 to 20. Extra launches wait, the issue says why |
| `timeout_minutes` | how long one agent may work. The time the computer sleeps does not count |
| `bridge_port` | the port of [the bridge](#the-bridge) on `127.0.0.1`, 8797 by default. Restart the program after a change |
| `check` | a command before each launch. Exit code 0 allows it; otherwise the launch waits and the issue shows the first line the command printed. It gets `DOSKA_ISSUE`, `DOSKA_PROJECT` and `DOSKA_ROLE` |
| `worktrees` | where to put working copies; by default next to the settings (on Windows in `%LocalAppData%`, which does not roam). If git says "Filename too long", choose a short folder or run `git config --global core.longpaths true` |
| `projects.KEY.repo` | full path of the repository. On Windows write `/` or `\\` |
| `projects.KEY.base` | where new branches start; by default what is checked out in the repository |
| `projects.KEY.roles` | commands for this repository only, the same form as `roles`. They win over the common ones: first the role here, then `*` here, then the common role and the common `*` |
| `projects.KEY.agent_git` | `true` lets git inside the agent work with any repository; otherwise it sees only the worktree of the launch. Tests that create repositories need it. **It opens the computer:** a repository is also a set of commands git runs, and the agent can write one. Read [below](#what-opens-the-computer-up) first |
| `projects.KEY.git_remotes` | `true` lets git inside the agent use remote repositories. **It opens your access to them:** with your keys the agent can push any branch and send the code anywhere |
| `projects.KEY.git_hooks` | `true` lets git inside the agent run hooks. **It opens the computer:** the agent can write the hook. Read [below](#what-opens-the-computer-up) first |
| `roles.ROLE.command` | program and arguments for the agent's role on the board; `*` is for any other role |
| `roles.ROLE.env` | extra environment variables |
| `roles.ROLE.pass_env` | names of your own variables the agent gets too, for example `["ANTHROPIC_API_KEY"]`. **The agent can read them and write them to the board** |

- **The command is a list**, started directly, without a shell. `{issue}` is the only substitution, and it is always a
  key such as `TSK-12`. The title and text of the issue never get into it. A `.cmd` or `.bat` file needs a shell and is refused:
  name the `.exe`.
- **The environment of the agent is short:** where programs, your folder and temporary files are, the language, the proxy and certificates
  (`PATH`, `HOME`, `USERPROFILE`, `APPDATA`, `TEMP`, `LANG`, `HTTPS_PROXY` and the like). Your other variables, among them tokens and keys,
  do not get there until you name them in `pass_env`. If the proxy address contains a password, the agent sees it.
- **The program adds no flags of its own.** What the agent may do is exactly what the command says.
- **The agent's name** is in `DOSKA_AGENT`, next to `DOSKA_ISSUE` and `DOSKA_ROLE`. Its writes are signed with it without
  `author`.
- **The MCP file.** In a command, the path of `mcp.json` in the folder of the program (as the sample writes it) is replaced by
  a file made for this launch: the address of the bridge and a secret that works only for it.

## What an issue can make the agent do

Treat the text of an issue as written by a stranger: it is copied from letters, other people comment on it, and the agent reads it as a
task. What it can talk the agent into depends on the command, so this is the place to decide.

**The sample command lets an issue:**

- change and create any file of the worktree. The program commits it to the branch of the launch. **Read the branch before you
  run, build, merge or push it:** the first thing that executes code written there is you, and after a push it is your CI, which may take
  its workflow from that very branch;
- do on the board whatever the agent of the launch may do **in the project of the issue**, also in its other issues: read, comment,
  edit, move. Other projects and the settings are closed to it;
- write to the board everything the agent can read, and whoever reads the board will see it;
- spend your Claude limits, up to `--max-turns` and `timeout_minutes`.

**What the agent can read:** all files of the worktree, so the whole project at the commit the work starts from, with any key that lies in the
repository. Files that git decrypts on checkout (git-crypt and the like) are plain text there: the agent can copy such text into a new file, and it
will be committed unencrypted.

**It does not let it** run commands, programs or tests, open the network, delete files, or read and write files outside the worktree. The parts that do this:

| In the command | What it does |
|---|---|
| `--tools` | of the built-in tools, only reading, searching, editing and writing files. There is no shell, no web and no subagents |
| `--restricted` | your own Claude Code settings and those of the repository (allow rules, hooks, plugins) do not apply, file tools stay inside the worktree. In our checks `CLAUDE.md` was not loaded either, so the prompt asks to read it |
| `--strict-mcp-config`, `--mcp-config` | of the MCP servers you set up, only the board is connected. A server built into Claude Code itself may remain; its tools are not in the list of what is allowed |
| `--allowedTools` | what is allowed: the board and changes of files in the worktree. The `.git` file and the settings of Claude Code stay closed |
| `--permission-mode dontAsk`, `--permission-prompts none` | there is nobody to ask, so what is not allowed is denied |

These are checks of Claude Code, not walls of the system: a mistake in them is possible.

The program also keeps git from running what the agent wrote. After the agent it commits by itself: it names the repository directly, whatever
happened to the `.git` file of the folder, runs no hooks and no filters except Git LFS, and does not sign.

On your side, run `git config --global safe.bareRepository explicit` once: then git ignores a repository that hides in an ordinary folder of
someone's branch. And look at `.lfsconfig` before you push a branch: it can change the address Git LFS sends files to.

### Projects with tests

An agent that cannot run tests checks less. For a repository where you accept that, name the commands:

```bash
doska-runner add -test "go test ./..." demo ~/work/demo
```

This writes `projects.demo.roles` and turns on `agent_git` for this project; in all others the agent still has no shell. `-test` can be repeated:
`./gradlew test --offline`, `flutter test`, `dotnet test`. To change the list, run `add` again with all the commands;
`add -no-test demo ~/work/demo` takes the shell and `agent_git` away. `add` without either keeps what was there. `status` shows the commands.

**It opens the computer.** The agent writes the code that the tests run, so whoever writes to issues of this project can run anything here as
you: read your keys, use the network, change other folders. No permission rule changes that. Turn it on only where everyone who writes to the
board is trusted; otherwise see [below](#what-opens-the-computer-up).

What the rules still do is keep the agent to its task. Checked on Claude Code 2.1.357 in Windows, with `go test ./...` allowed:

| | |
|---|---|
| Refused | other options of the same command (`-exec`, `-toolexec`), `GOFLAGS=…` and `PATH=…` in front of it, `export PATH=…`, a second command after `;` or `&&`, `$( )`, a pipe into a writing command, `sed -i` and the `e` and `w` commands of `sed`, `awk`, `tar`, `cp`, `rm`, `touch`, `find -exec`, `git`, `ps`, reading and writing outside the worktree |
| Not refused | commands that only read inside the worktree (`ls`, `cat`, `grep`, `sed -n 1p`), a redirect of the output into a file of the worktree, `timeout 60` or `cd SUBFOLDER &&` in front of the command, `echo $HOME` and other variables that Claude Code considers harmless |

A rule without `*` allows exactly the text in it. With `*`, as in `Bash(go test *)`, it allows any options too, so `-test` does not accept it.

### What opens the computer up

After any of these an issue can run any command on this computer as you:

- a test or build command (`add -test`, `Bash(npm test)` in `--allowedTools`): the agent edits what this command runs;
- a shell with a wider list, or with `--permission-mode acceptEdits`, which allows `sed`, `cp` and `rm` by itself;
- git in `--allowedTools`, above all together with `agent_git` or `git_hooks`: git runs commands from the
  settings of a repository, and the agent can write a repository;
- removing `--restricted`, if your settings or those of the repository allow more than this file;
- `--dangerously-skip-permissions`.

Agents that have to run tests are useful, so this is a normal choice for a board where only people you trust write. Otherwise do it under a
separate account of the system, in a container or in a virtual machine without your keys and passwords.

## The bridge

`doska-runner` answers MCP at `http://127.0.0.1:8797/mcp` and passes the calls to the board over `https`. Each caller has its
own local secret, and the program puts that caller's token of the board in its place: a launched agent gets the token of its
launch, your own sessions get the token you gave to `login`. No token of the board gets to an agent, its environment, its
command line or the log.

`?tools=`, session headers and streamed answers pass unchanged. A request may be up to 32 MB. Requests of web pages are
refused (a foreign `Host` or any `Origin`), and so is anything without the local secret. The certificate of the board is
always verified, and there is no setting to turn that off: a private authority has to be installed in the system.

### When the connection breaks

| What the agent is told | Meaning |
|---|---|
| `Not sent` | the request did not reach the board; repeat it when the connection is back |
| `No answer … changes nothing` | a call that only reads failed twice; repeat it |
| `UNKNOWN whether it was done` | a write was sent and no full answer came (a broken connection, `5xx`). The bridge never repeats it by itself. Read the issue first |

If the agent sends the very same call (same tool, same arguments) after `UNKNOWN`, the bridge holds it back once and says
why; sending it once more passes. This memory lasts 30 minutes and lives in the running program: after a restart it is
gone. It is not a guarantee of the board: two calls with different arguments are two writes.

### Your own Claude Code on the same computer

```bash
doska-runner login     # give it a personal token of an agent account (dsk_…)
doska-runner connect   # prints the two commands for Claude Code
```

Your sessions and launched agents work side by side. `connect` prints a secret: whoever has it can act on the board as
that account while the program runs. It is kept in `bridge.key` next to the settings; `logout` deletes it.

### Moving the laptop from a local board to a remote one

1. On the remote board set `TASKBOARD_ISSUE_SECRET`, make a runner for the project, give the agent accounts a role in it and
   create a personal token for your sessions. Moving the data is described in [setup.md](setup.md).
2. `doska-runner stop`, then `doska-runner login` with the new address (`https://…`), the runner token and the personal token.
3. `doska-runner status`, then `doska-runner install` (or `run`).
4. `doska-runner connect` and run the two printed commands: the first removes the old `doska` server of Claude Code, the
   second adds the bridge. Also remove a `doska` entry with a token from the `.mcp.json` of your repositories.
5. Check in a new session that the board answers, then stop the local board.

The address of the bridge does not change when the board moves again: run `login` and nothing else.

## What happens to the code

Each launch gets its own git worktree and branch, `agent/TSK-12-7` (issue and launch number). Your checkout and your branches
are not touched.

After the agent ends, however it ended:

- the program commits everything the agent left, except ignored files, to that branch. The message has the issue key and title, the author is
  you, as git knows you; the issue shows the name of the branch. The agent does not have to commit;
- the worktree is removed, an empty branch too;
- what cannot be committed is kept in the folder, and the issue says so: the agent created another git repository inside (**do not run git
  in such a folder**, delete it), left a folder that git takes for a repository, changed files that go through a git filter
  of yours other than Git LFS, wrote more than 300 MB or 20,000 files, or left its branch.
  `doska-runner status` says how many folders there are, `git worktree list` shows them. Remove them yourself: `git worktree remove FOLDER`.

The program never merges, pushes or deploys.

## Stopping and failures

- **Stop** on the issue ends the agent with the processes it started. The same happens when the time is up and when the agent itself
  has finished but left something running. On Windows (Job Object) nothing can escape, but the agent gets no warning: a killed program can leave
  a file half-written. On Linux processes that left the group of the agent are found too. **On macOS this is not tested:** a process that
  detached itself on purpose may survive Stop; look for it in Activity Monitor.
- **No connection**: the agent keeps working, the program reconnects by itself, also after sleep or a network change. If the launch
  was given to someone else in the meantime, the agent is ended.
- **The program ends** (Ctrl+C, `doska-runner stop`, sign-out): its agents end too and the launch is reported as failed. If the program was
  killed or crashed, the agents end as well: on Windows the system does it, elsewhere a small guard process that holds each agent and its time
  limit. If the guard was killed too, the next start finds what is left, by a random mark and the start time rather than the process number alone.
- **The computer slept**: the agent goes on where it stopped, unless the board has given the launch up as lost by then; in that case the agent is ended.
- **The keyring is locked** (a background start, SSH): the program waits 15 seconds, writes that to the log and ends; the service tries again.
  Unlock it or use `login -file`.
- **Another copy** with the same folder does not start.

`doska-runner logs` shows the program's own log. It is rotated (3 files of 2 MB); output of agents is kept for 30 days, and only its end once it passes 64 MB.

## Moving the board to another host

Run `doska-runner login`, type the new address and press Enter at the token to keep it. A running program notices within
seconds, and the bridge goes to the new address too. Agents and sessions keep their settings.

A board started from a backup or moved to Postgres revokes the tokens of runners. The program ends its agents and says that
the token is refused: create a new one on the board and give it to `doska-runner login`.

## Security

- `https` with a verified certificate; plain `http` only to this computer. Redirects are not followed.
- The token is kept in Credential Manager, Keychain or Secret Service (`secret-tool`). Where there is none, or with `login -file`, it is
  in a file only you can read. The address is stored with it, so an edited settings file cannot send the token elsewhere.
- The token for your sessions is kept together with the runner token. An `mcp.json` with a token left by an earlier version is
  moved there and deleted.
- What a launched agent reads in its MCP file opens only the bridge, only for that launch. An agent that can run programs runs
  as you, and can read `bridge.key`, the files of other launches and, with the file store,
  the `credential` file with the tokens of the board.
- The token of the runner is not accepted as an argument and does not get into logs or the environment of agents. A program running under your
  account can still ask the system store for it: to keep agents away from it, run them under another account or in a container.
- A lost computer: revoke the runner in the project settings. Its stream closes at once.
