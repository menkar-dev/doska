**English** · [Русский](agent-launch.ru.md)

# Launching an agent from an issue

A person assigns an issue to an agent, or presses **Launch**, and a program on their computer (the *runner*) starts the
agent. This document is the contract between the board and the runner.

The board never starts a process and never calls out. It keeps a table of runs and answers requests; the runner
connects to the board. No port has to be open on the computer.

The usual case is a board on a server and a runner on a person's computer, over the internet. A board on the same
computer works the same way.

## Who can start a run

Only a person signed in to the browser: the owner, or an administrator whom the owner allowed to. The service that
creates a run takes a proof of a live browser session, and a token request has no session to prove. So none of these
starts anything: MCP, REST with a personal or the shared token, an import, a command or a bulk edit, an agent that
assigns an issue to itself.

A run appears when such a person, in a project where launching is on,

- changes the assignee of one issue to an agent, and the issue is open and not blocked;
- presses **Launch** or **Retry** on the issue.

An issue has at most one active run. While a run waits in the queue, choosing another assignee replaces or cancels it; a
run that has started is not touched: stop it first. Bulk edits, commands and creating an issue do not launch, even in
the browser.

The owner chooses the administrators in the project settings (**Agent launch**, **Who can launch**); the choice holds
for all projects. It is dropped when somebody other than that administrator or the owner changes the password or the
sign-in of the account, and when the account is disabled or stops being an administrator: enabling it again does not
bring the permission back.

Until the owner account has a password, nobody launches: the shared token opens the owner's session then. The first
password is set only on the computer where the board runs ([setup.md](setup.md)), never through such a session. A board
without `TASKBOARD_TOKEN` has no sessions, so launching is not available there.

A launch also assigns the issue to the agent, in the same transaction; the previous assignee stays in the history. A
launch by role assigns the issue when a runner takes it, because the name is known only then.

## States

| State | Meaning | Next |
|---|---|---|
| `queued` | waits for a runner | `claimed`, `stopped` |
| `claimed` | a runner took it and prepares the agent | `running`, `stopping`, `done`, `failed`, `stopped`, `lost` |
| `running` | the agent works | `stopping`, `done`, `failed`, `stopped`, `lost` |
| `stopping` | a person pressed Stop, the runner has not confirmed yet | `done`, `stopped`, `lost` |
| `lost` | the runner has been silent longer than the lease | `claimed`, `running`, `stopping` (it came back), `done`, `failed`, `stopped` (its place was taken meanwhile) |
| `done`, `failed`, `stopped` | final | none |

`queued`, `claimed`, `running` and `stopping` are active. A queued run that nobody took in 24 hours is stopped, and so
is one whose issue moved to another project: an old press must not start a process days later.

## Runner token

It is created in the project settings (**Agent launch**) and shown once: `dsr_<prefix>_<secret>`. It is not a user
token. It opens the addresses under `/api/v1/runner/` and nothing else, and no other token opens those. A runner sees
the projects it was added to. A revoked token closes the stream at once.

Send it as `Authorization: Bearer dsr_…`. A wrong token is rate limited like any other.

The runner sends the token over `https` with a verified certificate. Plain `http` it accepts for a local address only
(`localhost`, `127.0.0.0/8`, `::1`) and refuses to start with any other: otherwise the token travels in the open. It
does not follow redirects to another host either.

## Endpoints

All bodies are JSON, and `POST` needs `Content-Type: application/json`. Errors are
`{"error": "text", "code": "err.runs.…"}`.

### `GET /api/v1/runner/stream`

Server-sent events (`text/event-stream`). The stream only wakes the runner up; it never carries the run itself.

| Event | Data | What to do |
|---|---|---|
| `hello` | `{"protocol": 1, "lease_seconds": 90, "heartbeat_seconds": 30, "ping_seconds": 15}` | check `protocol`, remember the terms |
| `wake` | `{}` | read `/runner/runs`; sent right after `hello` and on every change |
| `ping` | `{}` | nothing; no event for 45 seconds means the connection is dead, reconnect |
| `bye` | `{}` | the board is stopping, the token is no longer valid or there are too many streams: reconnect with a pause |

`protocol` grows only when an older runner could not work with the board any more. A runner that meets a greater number
than it knows takes no new runs and says that it has to be updated; the runs it has go on. New fields and events appear
without a new number: skip what you do not know.

Reconnect with a growing pause (1 s to 30 s, with jitter). Nothing has to be resumed: a new stream begins with `wake`,
and the runs are read afresh. After sleep or a network change the old connection may look alive for a long time, so
the runner counts the 45 seconds itself and does not wait for an error from the system. A runner may hold 4 streams;
a fifth closes the oldest.

The board shows a runner as connected while its stream is open and it has asked for something in the last 90 seconds.

### `GET /api/v1/runner/runs`

```json
{"runs": [{"id": 7, "issue": "TSK-12", "project": "demo", "agent": "bot-dev-1", "role": "dev", "state": "queued", "mine": false}],
 "lease_seconds": 90, "heartbeat_seconds": 30}
```

Runs that can be taken now (launching is on, the project is below its limit), oldest first, and the active runs this
runner holds (`mine`). This is a full picture and not a feed with a cursor: the set is small, and a client that always
reads the current state has nothing to miss, whatever happened to the stream. Read it on every `wake` and at least once
a minute.

Only identifiers are sent, never the title, the text or anything to execute. What to run for a project and a role is
decided by the file on the computer. `issue`, `project`, `agent` and `role` are data and not parts of a command: a name
is free text of up to 200 characters. Look them up in that file, pass them as separate arguments or variables, never put
them into a shell line. `agent` may be empty in a queued run launched by role; the claim answers with the name.

### `POST /api/v1/runner/runs/{id}/claim`

`{"claim": "<random string, 16–128 characters>"}`. The runner invents the string and saves it to disk *before* the
request. It is the key to this run: two processes with one token cannot touch each other's runs, and a repeat after a
lost answer returns the same run.

`200` returns the run with `agent`, `role` and `lease_left_seconds` (always present, `0` when the lease is over). `409`:
`err.runs.taken`, `err.runs.limit`, `err.runs.off`, `err.runs.agent_busy` (the name works on another issue; the run
keeps waiting), `err.runs.agent_gone` (the run failed). After a `409` wait for the next `wake`.

### `POST /api/v1/runner/runs/{id}/heartbeat`

`{"claim": "…", "running": true}` every 30 seconds. `running` is true once the agent process exists. The answer is the
run: when `state` is `stopping`, end the agent with all its processes and finish the run as `stopped`.
`409 err.runs.ended` or `err.runs.not_yours`: the run is no longer yours, end the agent and forget it.

### `POST /api/v1/runner/runs/{id}/finish`

`{"claim": "…", "outcome": "done" | "failed" | "stopped", "reason": "exit code 1"}`. `reason` is optional, one line, cut
to 200 characters, shown on the issue. Repeating the request is safe: the first outcome stays. After Stop, `failed` is
recorded as `stopped`, and `done` stays `done`: the agent finished first.

### `POST /api/v1/runner/runs/{id}/defer`

`{"reason": "limit of the computer"}` on a queued run: it keeps waiting, the issue shows the reason. The claim clears
it.

### Answers

`409`, `404` and `401` are decisions: the run is not yours, the issue was deleted, the token was revoked. For a run in
progress each of them means "end the agent". A network error, `429` and `5xx` decide nothing: repeat the request with a
pause (`Retry-After` when it is there) and let the agent work. The board answers `503` when it cannot read its database.

`400`, `403`, `415` and other `4xx` mean a mistake in the runner, its settings or the proxy. They say nothing about the
run: do not end the agent, do not repeat the same request in a loop, show the text to the person.

One runner may send about 10 requests a second, 120 in a burst; over that the answer is `429`.

### Time

Only the board's clock counts. The runner receives durations (`lease_seconds`, `heartbeat_seconds`,
`lease_left_seconds`) and measures them with a monotonic clock; it never compares its own time with the board's.

## When something breaks

- **Connection lost.** The runner keeps the agent working and reconnects. Shorter than the lease: nobody notices.
  Longer: the run becomes `lost`; the next heartbeat brings it back if its place is still free. If a person has
  retried or stopped it, the project is at its limit, or the name works on another issue, the run is `stopped`, the
  answer is `409` and the runner ends the agent. Until then the old agent and a retried one may work side by side; the
  board warns the person before the retry.
- **The computer slept.** The same.
- **The board restarted.** Runs and leases are in the database. For one lease after the start nothing is marked lost,
  so runners have time to return.
- **The board was restored from a backup.** Unfinished runs are stopped, runner tokens are revoked and the choice of who
  can launch is cleared: a backup may remember what was cancelled later. The runner gets `401`, ends its agents and
  needs a new token. The board recognizes its own snapshots and a restored Postgres dump; mark any other copy with
  `doska -restored` before the start ([setup.md](setup.md)). Moving to Postgres and back counts as a restore.
- **Upgraded from a version without launching** that still holds launch data: the same reset happens once.
- **The runner restarted.** It reads the saved claims: for a living agent it sends heartbeats, for a dead one it
  finishes the run as `failed`. Without the file the run becomes `lost` in 90 seconds.
- **Two runners.** The claim is one conditional update in a transaction: one gets the run, the other gets `409`.
- **Stop and finish at the same moment.** The first one committed wins; the other sees the final state.

## The agent's name

The run carries the name the agent signs with. If the name belongs to the pool (Settings → Users → Agents), the claim
also takes the name for this issue, a heartbeat extends it, the end of the run returns it. One name does one issue at a
time; an agent outside the pool has no such limit. A run by role takes any free name of the role.

The runner tells the agent its name and issue. The agent signs its writes with that name: with its personal token it
happens by itself; with the shared token it passes `author`. It does not need `claim_agent`; if it calls it with this
name and this issue, it gets the same name.

## The bridge and the token of a run

`doska-runner` is also the way of the agents to the board: they connect to it on `127.0.0.1` by MCP, and it passes their
calls on ([runner.md](runner.md#the-bridge)). An agent never sees a token of the board. For a run the board issues a
*launch token*, only to the runner that holds the run:

- `POST /api/v1/runner/runs/{id}/token` with `{"claim": "…"}`, for a run in `claimed` or `running`. The answer is
  `{"token": "dsa_…", "name": "…", "title": "…", "expires_at": "…"}`. A new token replaces the previous one, so the runner
  simply asks again when the board stops taking it. `409 err.runs.no_token_secret`: the board has no
  `TASKBOARD_ISSUE_SECRET`; `err.runs.token_agent`: the agent is missing, disabled or an administrator.
- It is a session token of an agent ([setup.md](setup.md#agent-tokens)) bound to the run. It works on `/mcp` only and
  acts as the agent of the run: writes are signed with that name, `claim_agent` and `release_agent` are refused.
- Its rights are those of the agent narrowed to the project of the run, without administration. The agent needs a role
  in the project (Settings → the project → Access), or it sees nothing there.
- It works while the run is `claimed` or `running` with a live lease and a runner that is not revoked. Stop, finish, a
  lost run and a revoked runner revoke it; so does a changed issuing secret. A run that comes back from `lost` asks for
  a new one.

## Project settings

Off by default. Someone who can launch turns it on in the browser and sets how many runs may be active at once (1–20, 1
by default). Turning it off cancels the waiting runs; the working ones go on until they end or someone stops them.

The settings journal records who turned launching on or off, allowed an administrator to launch, created or revoked a
runner, launched, stopped and retried.

## Behind a proxy

The stream sends `X-Accel-Buffering: no` and a ping every 15 seconds, which keeps it alive through the usual idle
timeouts (60 seconds in nginx). Caddy and nginx pass it on as is; for another proxy turn buffering off for
`/api/v1/runner/stream` and keep the read timeout above 15 seconds. Compression must not hold events back. If a proxy
still does, launches are late by up to the runner's own reading interval and nothing is lost.
