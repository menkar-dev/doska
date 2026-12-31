**English** · [Русский](setup.ru.md)

# Setup and operation

## Settings

Settings are optional. They live in `.env` next to `compose.yaml`; `.env.example` is the template. The ones you are likely to need:

| Key | Default | Meaning |
|---|---|---|
| `TASKBOARD_ISSUE_SECRET` | empty | agents exchange it for short-lived tokens, at least 32 characters; empty: none are issued ([agent tokens](#agent-tokens)) |
| `TASKBOARD_AGENT_TOKEN_MINUTES` | `60` | how long an unused agent token lives, 5-1440 |
| `TASKBOARD_TOKEN` | empty | the shared token of older installations, at least 16 characters |
| `DOSKA_ADMIN_PASSWORD` | empty | first password of the `owner` account, at least 12 characters; ignored once a password is set. A shorter one stops the start: the reason is in `docker compose logs` |
| `TASKBOARD_SHARED_TOKEN_MODE` | see below | `on`, `warn` (accept and log), `off` (refuse). Unset: `warn` for a board that existed before agent tokens, `off` for a new one and for any board with `HTTPS_ONLY` or an outside name in `ALLOWED_HOSTS` |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | host names the board answers to |
| `TASKBOARD_SECRET_KEY` | empty | key the tokens of git servers and the secrets of the [second step](#second-step-at-sign-in) are encrypted with, at least 32 characters; empty: no token can be saved and the second step cannot be turned on |
| `SECOND_STEP` | `false` | `true`: people may turn on the [second step](#second-step-at-sign-in); otherwise it is not shown anywhere |
| `PUBLIC_URL` | empty | the board's address written into the git hook script; empty: the address the script was downloaded from |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_NAME` | empty | sign-in through your identity provider ([single sign-on](#single-sign-on)); needs `PUBLIC_URL` |
| `HTTPS_ONLY` | `false` | `true`: from outside the board is reached over https only, see below |
| `TRUSTED_PROXIES` | empty | addresses and networks of your proxy; only its `X-Forwarded-For` is read |
| `TASKBOARD_HEALTH_SECRET` | empty | secret for `/healthz`, only for external monitoring |
| `POSTGRES_PASSWORD` | made at first start | password of `taskboard_owner`, the owner of the database schema ([database passwords](#database-passwords)) |
| `TASKBOARD_APP_PASSWORD` | made at first start | password of `taskboard_app`, the role the board works under |
| `DATABASE_URL`, `MIGRATE_DATABASE_URL` | the `postgres` service | the URL of the board's role and of the schema owner; set them only to add connection parameters. The database is always the `postgres` service of this `compose.yaml` |
| `PG_BACKUP_KEEP` | `14` | how many daily dumps to keep |
| `BACKUP_STATE_FILE` | set by compose | where the board reads the time of the last dump; empty in `.env`: no check |
| `COMPOSE_PROFILES` | empty | `offsite`: send the copies to [a second place](#a-second-place-for-the-copies) |
| `BACKUP_SECOND_DIR`, `BACKUP_SECOND_SSH` | empty | that place: a folder, or `[user@]host:path`; one of the two |
| `BACKUP_SECOND_SSH_PORT`, `BACKUP_SECOND_CONF` | `22`, `./offsite` | the SSH port; the folder with the keys |
| `TZ` | `UTC` | time zone of the board, an IANA name such as `Europe/Berlin`: dates and times in the journal, days of sprints and reports |

Apply changes with `docker compose up -d`.

The board also reads the variables below. `compose.yaml` does not pass them from `.env`: add the ones you need to
the `environment` of the `doska` service.

| Variable | Default | Meaning |
|---|---|---|
| `DOSKA_DEMO` | `on` | `off`: a new board gets no demo project |
| `DOSKA_EXTENSIONS` | `on` | `off`: no extension rule is asked, whatever is installed |
| `BACKUP_KEEP` | `14` | files of deleted attachments are removed after this many days plus one; keep it no smaller than `PG_BACKUP_KEEP` |
| `ATTACH_MAX_MB` | `10` | size limit of one attachment, 1–1024 |
| `ATTACH_TOTAL_MB` | `2048` | size limit of all attachments, `0`: no limit |
| `SIMPLE_MAX_COLUMNS` | `8` | columns a project in the simple mode may have, 5–30 |
| `TRUST_FORWARDED_PROTO` | `false` | `true` only behind your own TLS proxy (without `HTTPS_ONLY`) |

## Database passwords

Nobody has to set them. On every `up` the one-shot service `secrets` takes each password from `.env`, else keeps the one
it already has, else makes a random one, and leaves it in a volume: `secret-owner` (the schema owner: `postgres`,
`pgowner`, `migrate`, `approle`, `pgbackup`) and `secret-app` (`approle` and the board, which never sees the schema owner's).

- Passwords in `.env` win, so an installation that has them goes on as before. Removing the lines keeps the last values.
- If the schema owner's password in use differs from the one the database holds (the volume is lost, `.env` changed), the
  service `pgowner` sets it in the database and says so in `docker compose logs pgowner`. The data is not touched:
  `docker compose up -d` is all it takes.

## Access

- **Browser**: sign in as `owner`. The first password, and a forgotten one, is set only on the computer where the board
  runs: `echo 'PASSWORD' | docker exec -i doska /doska -set-password owner` (without Docker:
  `./doska -set-password owner` with the board's `DB_PATH` and `DATABASE_URL`). While the `owner` account has no password, nobody
  signs in. In `cmd.exe` leave the quotes out: there they become a part of the password. Or put `DOSKA_ADMIN_PASSWORD`
  into `.env` before the first start. Change the password later on the page of your account.
- **Agents**: an agent works with a short-lived token it gets for the issuing secret ([agent tokens](#agent-tokens)),
  or with a long-lived personal one from Settings → Users → Agents → Tokens (`docker exec doska /doska -token-for NAME`,
  shown once).
- **Display names**: in Settings → Users an administrator renames a person or an agent. Pages show this name; data,
  the API, MCP and search keep the signature, which does not change. A new agent may get one right away.
- **Names**: a write is signed only with a name from Settings → Users → Agents; an unknown name is refused and creates
  nothing. Give agents a pool role (`dev`, `review`, `qa`, …): an agent token takes a free name of the role, more names
  are taken with the MCP tool `claim_agent` (or `POST /api/v1/agents/claim`) and returned with `release_agent`. Role
  filters of reports (`view=`, `role=`) expect the pool roles to be exactly `dev`, `review`, `qa`.
- **Cleaning up agents**: on the same page, filter by inactivity, select agents, then merge them into one (the other
  names become its aliases) or remove them from the directory. History and comments are not rewritten.
- **External sign-in**: [single sign-on](#single-sign-on). An identity is linked to a person explicitly, in Settings →
  Users → Sign-in links; users are never matched by name or e-mail.
- **Saved filters**: a member (or an agent) sees someone else's filter only if the versions and issues it names are
  visible to them, and `text`, `title`, `description`, `assignee` or `creator` only next to a visible `project =`.

Without signing in the board serves only the sign-in page and its style sheet; `POST /api/v1/agent-tokens` answers
to the issuing secret alone. Nothing about access depends on the client address, `Host` or `X-Forwarded-*`. The key
that signs browser sessions is `session.key` next to the database (created at the first start). A session ends after 7 days without requests and lasts 30
days at most. A new password needs 8 characters, 12 for an administrator and `owner` (also
`DOSKA_ADMIN_PASSWORD`: while `owner` has no password, a shorter one stops the start with an error); existing passwords keep working. Changing or resetting a password revokes the
person's personal tokens unless you untick the box (`-keep-tokens` with `-set-password`).

Failed sign-ins and wrong tokens are rate limited per address (IPv6: per /64) and per username. Correct credentials
do not use up the limit; under continuous guessing a password sign-in may answer 429 for a while.

`/healthz` answers `ok` to a request with the `X-Health-Secret` header, otherwise 404. Without
`TASKBOARD_HEALTH_SECRET` a random secret is created at start, and only the container's own check
(`docker exec doska /doska -health`) can use it.

## Single sign-on

People can sign in through an identity provider that speaks OpenID Connect: Keycloak, Authentik, Google, Entra ID and
others. The board works with one provider; passwords keep working next to it.

1. At the provider create a confidential web application with the redirect address
   `https://board.example.com/login/oidc/callback` and the scope `openid`.
2. Fill `.env` and run `docker compose up -d`:

   ```text
   PUBLIC_URL=https://board.example.com
   OIDC_ISSUER=https://id.example.com/realms/company
   OIDC_CLIENT_ID=doska
   OIDC_CLIENT_SECRET=...
   OIDC_NAME=Keycloak
   ```

   `OIDC_NAME` is the word on the button. `OIDC_ISSUER` is the address before `/.well-known/openid-configuration`; for
   Entra ID take the one of your tenant, not `common`.
3. Link the people. A person presses the new button; the board answers with the provider and the identifier. The
   administrator enters both in Settings → Users → Sign-in links of that person. From then on the button lets them in.
   Whoever owns the identifier gets the account, so take it only from the person themselves: in person or in a chat you
   trust, or copy it from the provider.

Good to know:

- Nobody gets an account by signing in: the administrator creates it first. `owner` signs in with the password only.
- A [second step](#second-step-at-sign-in) turned on at the board is still asked.
- Blocking a person at the provider stops new sign-ins, not the open ones: disable them on the board too.
- `OIDC_ISSUER` and `PUBLIC_URL` must be https; plain http is accepted for `localhost` only.
- When the button does not let people in, the reason is in `docker compose logs doska`, in the lines with `oidc:`.

## Second step at sign-in

Off by default and not shown. With `SECOND_STEP=true` and a restart everyone can turn it on for themselves on the account page: the password, then the QR code into an authenticator app (any
app for time-based one-time codes), then the code the app shows. The board then shows ten recovery codes, once. From then
on signing in takes the password and a code. It needs `TASKBOARD_SECRET_KEY` (`openssl rand -hex 32`); keep the key with
your backups. Keep the clock of the server right: a code is taken within one step of 30 seconds either way.

Five wrong codes from the app in a row, and the board stops taking them for that account: for 1 minute, then 5, 15
and 60 with each further wrong one, until a right code. Recovery codes are taken meanwhile, so nobody who knows your
password can lock you out. Five wrong codes also end the sign-in that waits for one: the password is asked again. Pauses
and ended sign-ins are written to the audit; if you did not cause them, change your password.

Turning it off and making new recovery codes ask for the password and a code, and end your other sessions. A global
administrator can require the second step from global administrators (Settings, Users): one who has not turned it on
sees only the page where it is turned on. Tokens of agents, REST, MCP and `doska-runner` work as before.

**A lost phone**, in this order:

1. Sign in with a recovery code instead of the code from the app, then turn the second step off and on again.
2. No recovery codes: another global administrator resets it (Settings, Users, "Reset second step"). Then the password
   alone lets you in; turn it on again.
3. The owner, or the only administrator: run on the server
   `docker exec doska /doska -reset-second-step owner` (without Docker: `./doska -reset-second-step owner` with the board's
   `DB_PATH` and `DATABASE_URL`), with the name of the account.

Resets end the sessions of the person and are written to the audit.

Taking `SECOND_STEP` away later does not switch it off for those who have it: they are still asked for a code and can turn
it off on the account page. Nobody is required to have it any more.

**A lost or changed `TASKBOARD_SECRET_KEY`.** Codes from the apps can no longer be checked; recovery codes still work,
and the list of users says what is wrong. If the former key is in a backup of `.env`, put it back and restart: nothing
else is needed. Otherwise set a new key and have everyone set the second step up again: a person with a recovery code
signs in, turns it off with another recovery code and turns it on; the others are reset as above
(`-reset-second-step` for the owner). While there is no key, nobody can turn the second step on, so administrators who
are required to have it and do not cannot get past that page until a key is set.

## Agent tokens

Set `TASKBOARD_ISSUE_SECRET` (`openssl rand -hex 32`). The secret does one thing: it issues tokens to agents that have a
pool role. It reads nothing, and it never gives a token of a person, of `owner` or of an administrator agent.

```bash
# the secret goes in a header; -K - keeps it out of the process list
printf 'header = "X-Issue-Secret: %s"\n' "$SECRET" |
  curl -s -K - -H 'Content-Type: application/json' -d '{"role":"dev","card":"TSK-1"}' \
  http://127.0.0.1:8095/api/v1/agent-tokens
# {"token":"dsa_…","name":"bot-dev-1","role":"dev","card":"TSK-1","expires_at":"…"}
```

- The token names one free agent of the role (`card`: the one that held the card last is preferred; `name` asks for a
  particular one) and has that agent's roles in projects. It works on `/api/` and `/mcp`, not on the pages.
- It lives `TASKBOARD_AGENT_TOKEN_MINUTES` after its last use, at most 24 hours. `GET /api/v1/agent-tokens/self` shows
  its names and term; `DELETE` on the same address revokes it and frees the names. An administrator revokes it by
  releasing the agent's name or disabling the agent. Changing or removing the secret ends every token.
- A 401 means: ask for a new token with the secret. No person is needed. Names taken with `claim_agent` are gone with
  the old token: take them again.
- Several agents of one session share the token: each takes its own name with `claim_agent` and signs with `author`.
  The token signs with no other name, and each write is checked by the rights of the name that signs.

**Claude Code.** Keep the secret in `~/.config/doska/issue.secret` (`chmod 600`) and run
`DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh` (on Windows from Git Bash). It registers
the server with `headersHelper`, which runs `scripts/agent-token.sh` at each connection, and again after a 401.
`DOSKA_ROLE` picks the pool role (`dev`).

The script keeps the token in `~/.cache/doska` (readable by the user only) and reuses it while the board accepts it;
it takes a new one after a 401 and half an hour before the 24-hour limit. A killed terminal therefore leaves nothing
behind. Sessions of one user with the same role share the token and its first name:

- a write without `author` carries that name in every such session; a session that needs a name of its own takes one
  with `claim_agent` and signs with `author` (the token accepts it from any of these sessions);
- such a name is held like any claimed one: writes under it extend it, `release_agent` returns it, and it lapses after
  the lease time of the board;
- `DELETE /api/v1/agent-tokens/self` ends the token for all of them; the next connection gets a new one.

A role needs one agent for each user or `DOSKA_TOKEN_CACHE` file, one for each name claimed at the same time, and one
spare for the hand-over at the 24-hour limit. A token carries the rights of every name it holds, and file uploads are
checked by the rights of the first name.

**Scripts** that used the shared token take a token the same way, from the same cache:

```bash
TOKEN=$(scripts/agent-token.sh token lead)
```

**Switching an existing board off the shared token**: set the secret and give agents pool roles; leave the mode at
`warn` and move scripts and MCP clients; when Settings → Users → Shared token shows no new requests, set
`TASKBOARD_SHARED_TOKEN_MODE=off`.

## Tool sets for agents

A connection can take only the tools of a role, so their descriptions fill less of the agent's context: add
`?tools=<set>` to the address (`http://127.0.0.1:8095/mcp?tools=dev`) or send the header `X-Doska-Tools: dev`.
Without either, every tool is listed, as before. The server instructions follow the set.

| Set | Tools | About tokens | What is in it |
|---|---|---|---|
| `dev`, `review`, `designer` | 12 | 4,800 | read, search, move, comment, link and attach; take a name |
| `qa` | 13 | 5,700 | `dev` and `create_task` |
| `analyst` | 19 | 7,200 | `qa`, unlinking, bulk edit, projects, labels, versions, sprints |
| `lead` | 46 | 12,800 | everyday work, without administration |
| `admin` | 35 | 7,600 | projects, workflows, labels, settings, sprints, versions, audit |
| `all` (default) | 69 | 22,100 | everything |

Tokens are counted as characters / 4 of the tool list and the instructions. The exact list is in
`internal/mcp/toolsets.go`. A call to a tool outside the set is refused with the names of the sets that have it; an
unknown set name, or a parameter and a header that differ, refuse the connection.

A set is **not a permission**: it only shortens the list. What a token may read and write is the same with every set.

Claude Code — a server entry per role:

```bash
claude mcp add --transport http --scope user doska-dev "http://127.0.0.1:8095/mcp?tools=dev" --header "Authorization: Bearer <token>"
```

To give one subagent its own set, define the server in the agent's definition (`.claude/agents/dev.md`):

```yaml
---
name: dev
description: Developer for a board issue.
mcpServers:
  - doska-dev:
      type: http
      url: http://127.0.0.1:8095/mcp?tools=dev
      headers:
        Authorization: Bearer ${DOSKA_DEV_TOKEN}
disallowedTools: mcp__doska
---
```

If your version of Claude Code does not expand `${…}` in an agent's file, keep the server in `.mcp.json`, where it is expanded.

A subagent inherits the servers of the session, so a full `doska` entry configured next to it stays visible unless
`disallowedTools` withholds it (or remove that entry). Tool names carry the server name (`mcp__doska-dev__get_task`):
permission rules and agent `tools` lists written for `mcp__doska__*` need the new name.

Claude Code by default loads tool descriptions on demand (tool search): there a set saves much less, mostly the tool
names and the instructions. The full saving applies to clients that put every description into the context.

Codex (`~/.codex/config.toml`):

```toml
[mcp_servers.doska]
url = "http://127.0.0.1:8095/mcp?tools=dev"
bearer_token_env_var = "DOSKA_TOKEN"
```

## Behind a TLS proxy

```bash
# .env
ALLOWED_HOSTS=127.0.0.1:8095,localhost:8095,board.example.com
HTTPS_ONLY=true
TRUSTED_PROXIES=172.18.0.1
```

With `HTTPS_ONLY` the session cookie is `Secure` with the `__Host-` prefix, responses carry HSTS, and you can sign in
over https only; `localhost` and `127.0.0.1` keep working over http. Sign in again once after turning it on.

`TRUSTED_PROXIES` is the address your proxy reaches the container from (for a published Docker port, the gateway of
the container network). Without it all clients share one address and one limit. List only the proxy itself. It must
pass `Host`, set `X-Forwarded-Proto` itself and append to `X-Forwarded-For`. Caddy does this as is
(`reverse_proxy 127.0.0.1:8095`); nginx:

```nginx
server {
    listen 443 ssl;
    server_name board.example.com;
    ssl_certificate     /etc/ssl/board.crt;
    ssl_certificate_key /etc/ssl/board.key;
    location = /healthz { return 404; }
    # agent tokens are issued inside only; /api/v1/agent-tokens/self stays open for the agents
    location = /api/v1/agent-tokens { return 404; }
    location / {
        proxy_pass http://127.0.0.1:8095;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
    }
}
```

Caddy needs the same rule: `respond /api/v1/agent-tokens 404` before `reverse_proxy`. Publish only the proxy and keep
the board's port on `127.0.0.1`.

## Git: branches, commits, pull requests and tests in issues

Settings → Project → Git (project administrators): **Add a repository** and type `owner/name` or paste its link. The
board reads it from GitHub every 5 minutes, so it needs no address reachable from outside. A branch or commit that names
an issue key of the project (`ABC-12`, former keys too) shows up in that issue under "Code", and the board card gets a
mark. Git never changes an issue's status.

First time:

1. Set `TASKBOARD_SECRET_KEY` and restart. It must be random (`openssl rand -hex 32`), not a phrase. Changing it means
   entering the tokens again.
2. A global administrator, signed in with a personal account (not with `TASKBOARD_TOKEN` or as an agent),
   sets one token for the whole board: on the first visit of the Git settings, or under Settings →
   Workspace → **Git servers**. Make a [fine-grained personal access token](https://github.com/settings/personal-access-tokens)
   for the needed repositories only, with read access to **Contents**, **Pull requests**, **Actions** and **Commit
   statuses** (the "Create on GitHub" link fills them in). *Contents* is what branches and commits need. The board only
   reads and never asks for the code; it cannot check what else a token may do, and never shows it again. A token of
   GitHub belongs to one owner (a user or an organization), so private repositories of two owners are not readable with
   one token yet.
3. The project administrators add the repositories of their projects.

What is read:

- Branches other than the main one whose name or commits carry issue keys. The number of commits is the number the
  branch has and the main one has not; an issue shows the newest 20. On the first reading of a branch with more than 100
  own commits, keys named only in older ones are not seen.
- The first 300 branches of a repository. A renamed repository reads as "No access": remove it and add it again.
- Pull requests whose branch or title names an issue; one from a fork only if its author is the owner, a member or a
  collaborator. An issue keeps the 20 newest. Test results are those of GitHub Actions and commit statuses.
- Search: `branch is not empty`, `branch ~ fix`, `pr = open`, `pr = merged`, `pr is empty`.

If the token lacks a permission, what it may read is still shown and the page names the missing one. Without a
connection the last data stays, with its time. **Remove** takes a repository's branches, commits and pull requests off
the issues. Deleting the token stops the reading and leaves what was read.

**Who sees what.** The one token may read repositories a project administrator may not. An administrator of a project
can add any repository the token reads, and then sees, in the issues of that project, the branch names, commit titles
and pull requests that name its keys; he also learns whether a repository exists. Give the token only the repositories
all project administrators may see.

**Requests.** GitHub allows 5000 an hour for a token; unchanged answers are free. With 20 repositories of 10 branches
and 5 open pull requests each, the first reading takes about 660 requests (about 760 with 100 pull requests in each), a
round with nothing new about 260, none of which count, and a push to a branch about 3. A round reads at most 10 changed
branches and 20 test results of a repository; near the limit the board waits for it to reset.

Upgrading: connections, links and the tokens projects had are kept. A project's own token is used until the common one
reads all repositories of that project without an error, and is deleted then (with an audit record).

### The hook script: repositories elsewhere, and branches not pushed yet

In the Git settings open **Not on GitHub, or a branch not pushed yet**: download `doska-git.sh`, get a repository token
and run the script inside the repository (Git Bash on Windows). It adds local hooks (post-commit, post-checkout,
post-merge, post-rewrite, pre-push); hooks that were there stay. A branch known from both the script and GitHub shows
once.

- Reports are queued in `.git/doska` and sent in the background: a commit or a push does not wait for the board, and
  what was not delivered goes with a later one.
- The token can only report for its repository; the board keeps its hash. "Remove" revokes it.
- When the script sees a GitHub remote, the list offers **Read from GitHub**.
- `sh doska-git.sh --remove` takes the hooks out.

### Writing a connector

A git server is a Go type with the methods of `GitServer`
([internal/service/git_server.go](../internal/service/git_server.go)): what it is, which repository a typed path or link
means, what a token may read, the branches with their commits, pull requests and test results. It takes and returns the
plain values of [internal/gitserver](../internal/gitserver/gitserver.go) and its few errors (token refused, permission
missing, not found, limit with the time to wait, network). It knows no projects or issues and stores nothing; the board
matches issue keys and writes. It must pass the contract tests
([internal/gitserver/gitservertest](../internal/gitserver/gitservertest/contract.go)) against a stub of its server, as
[the GitHub connector](../internal/github/github_test.go) does, talk only to its server's fixed host over https, follow
no redirect elsewhere, limit sizes and times, and never ask for code.

## Launching agents from issues

The board can ask a program on your computer (the *runner*) to start an agent when you assign an issue to it or press
**Launch**. Off by default, per project:

1. The `owner` account needs a password (Access, above). Nobody launches without it. The board also needs
   `TASKBOARD_ISSUE_SECRET`, which it uses to issue a token for each launch, and the agent a role in the project.
2. Settings → the project → **Agent launch**: turn it on, choose how many launches may run at a time.
3. **Connect a runner** there and copy its token (shown once). The token only takes launches of that project and reports
   on them; revoke it on the same page.
4. On the computer with your agents install the runner, `doska-runner`, run `doska-runner login` and paste the token (and, for your own sessions, a token of an agent), then
   `doska-runner add KEY FOLDER` and `doska-runner run`. Step by step: [runner.md](runner.md).

Only the `owner` account launches, and the administrators it allows there (**Who can launch**), and only from the browser: a change made through MCP, the API or by an agent
itself starts nothing. The runner connects to the board, so no port is opened on the computer. When the board is on
another machine, put it behind TLS (above). States, limits and the runner's protocol: [agent-launch.md](agent-launch.md).

## Backups

The `pgbackup` service makes a daily dump and copies the attachment files next to it, into `attachments/` of the
`pgbackups` volume; only new files are copied, and a file stays while any kept dump lists it, whatever `BACKUP_KEEP`
says. A dump whose files could not be copied is not kept. The container turns `unhealthy` (`docker compose ps`) when
there has been no good daily dump for 26 hours. `scripts/pg-restore-check.sh` proves that the last dump can be
restored.

The board says it too. When the last daily dump is older than 26 hours, or there is none after an hour of running,
global administrators see a line on every page, and `/healthz` answers a second line, `backup: late`, with the same
status. `pgbackup` writes only the time of that dump into the `backup-state` volume; the board reads it and has no
access to the copies. Dumps with another prefix (`pgbackup once predeploy`) do not count. Without the `pgbackup`
service, put an empty `BACKUP_STATE_FILE=` into `.env`. An installation from an earlier `compose.yaml` has the check
off until it takes the new file.

The copies are on the same disk as the board. Set up [a second place](#a-second-place-for-the-copies), or move them
elsewhere regularly:

```bash
docker compose cp pgbackup:/backups ./doska-pg-backups
```

If you have a `.env`, keep it with them: it is not in the copies, and without the same `TASKBOARD_SECRET_KEY` the
tokens of git servers in a restored database cannot be read. Nothing else has to be copied: a new computer makes database
passwords of its own. There put `.env` back (if any), prepare the server and bring the copies in, then restore as below,
the attachment files included:

```bash
docker compose up -d --wait postgres pgbackup
# an empty schema brings the role of the board, a dump cannot be loaded without it
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose cp ./doska-pg-backups/. pgbackup:/backups/
```

To restore a dump, load it into a new database, check it, and only then swap the names:

```bash
docker compose run --rm --no-deps pgbackup once prerestore   # what there is now
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'CREATE DATABASE taskboard_restore' -c 'REVOKE TEMPORARY ON DATABASE taskboard_restore FROM PUBLIC'
docker compose run --rm --no-deps --entrypoint pg_restore pgbackup \
  -h postgres -U taskboard_owner -d taskboard_restore --no-owner --exit-on-error --single-transaction \
  /backups/taskboard-YYYYMMDD-HHMMSS.dump
docker compose exec -T postgres psql -U taskboard_owner -d taskboard_restore -c 'SELECT count(*) FROM tasks'
```

If a step fails, the board still runs on its database: `DROP DATABASE taskboard_restore` and start over. When the new
one is right:

```bash
docker compose stop doska pgbackup
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'ALTER DATABASE taskboard RENAME TO taskboard_old' -c 'ALTER DATABASE taskboard_restore RENAME TO taskboard'
docker compose up -d   # applies the migrations to a dump older than the image
```

The old database stays as `taskboard_old`. Drop it when you no longer need it (before the next restore at the latest):
`docker compose exec -T postgres psql -U taskboard_owner -d postgres -c 'DROP DATABASE taskboard_old'`.

If the `taskboard-data` volume is lost too, or the dump is older than two weeks, put the attachment files back. A lost
volume also takes `session.key` with it: the board makes a new one, and everybody signs in again.

```bash
docker run --rm -v doska_pgbackups:/backups:ro -v taskboard-data:/data alpine sh -c '
  mkdir -p /data/attachments && cp -r /backups/attachments/. /data/attachments/ && chown 65532:65532 /data && chown -R 65532:65532 /data/attachments'
```

After a restore the board stops unfinished agent launches and revokes the runner tokens: connect the runners again and
choose again who can launch. The board notices a restored dump by itself. If you put back a copy made in another way (a
volume snapshot, copied files), run `docker compose run --rm --no-deps doska -restored` before the start.

**If you forget it, the board cannot tell**: launches that were waiting in the copy start agents again, and runner tokens
you revoked after the copy was made work again. Stop the board, run the command and start it; what the runners have
already started has to be stopped on their computers.

A restore also brings browser sessions, personal tokens, passwords and disabled users back to the state of the copy:
revoke, change and disable again what you did after it was made.

To undo a failed `scripts/deploy.sh`, restore its `predeploy-*.dump` the same way, but first run
`docker tag doska:previous doska:local`.

## A second place for the copies

The daily dumps, their lists and the attachment files can go to a second place by themselves: a folder (a network disk)
or another computer over SSH (SFTP). They are encrypted to your public key before they leave: the board's computer
cannot read what it has sent. They hold all issues, password hashes and sessions, so **keep the private key apart from
the board**, and keep a second copy of it: without it the copies are useless. Off by default.

1. On your own computer, not on the board's, make the key:

   ```bash
   gpg --quick-gen-key "doska backup" default default never
   gpg --armor --output backup.pub.asc --export "doska backup"
   gpg --armor --output doska-backup-secret.asc --export-secret-keys "doska backup"
   ```

   Keep `doska-backup-secret.asc` and its passphrase away from the board. Put `backup.pub.asc` into the folder
   `offsite/` next to `compose.yaml`.

2. Prepare the place. One board per folder. It must hold a file `.doska-backups`: without it nothing is sent, so a
   network disk that is not mounted is not taken for an empty folder.

   - A folder: `touch /mnt/nas/doska/.doska-backups`. The service writes there as `root`; on a network disk that does
     not allow this, give write access to the user it maps `root` to. A disk mounted after the service started is not
     seen by it: after mounting, run `docker compose restart pgoffsite`.
   - Another computer: make the directory and the file there, then a key for the board's computer to sign in with:

     ```bash
     ssh-keygen -t ed25519 -N "" -f offsite/id
     ssh-keyscan -t ed25519 nas.example > offsite/known_hosts   # compare the fingerprint with the server's
     ```

     Add `offsite/id.pub` to `~/.ssh/authorized_keys` there, preferably as `restrict,command="internal-sftp" ssh-ed25519 …`,
     which allows file transfer only. With another port use `ssh-keyscan -p PORT` and `BACKUP_SECOND_SSH_PORT`.

3. In `.env`, then `docker compose up -d`. One of the two addresses:

   ```bash
   COMPOSE_PROFILES=offsite
   BACKUP_SECOND_DIR=/mnt/nas/doska
   # or: BACKUP_SECOND_SSH=keeper@nas.example:doska-copies
   ```

The first start builds a small image (the `postgres` one with an SSH client). Check without waiting:
`docker compose exec pgoffsite bash /tools/pg-second.sh once`, and `docker compose logs pgoffsite` afterwards.

The `pgoffsite` service looks every 10 minutes and sends what is missing, so a place that was away catches up. A copy
gets its name there only after it was read back and compared. Only the daily dumps are sent. The place keeps
`PG_BACKUP_KEEP` of them by the same rule as here, and an attachment stays while a kept copy lists it. When the newest
copy there is older than 26 hours, or there is none after an hour of running, global administrators see a line on every
page, `/healthz` answers a line `second backup: late`, and the service turns `unhealthy`. The board itself gets neither
the copies, nor the keys, nor the address.

Right after the setup try a restore: the `fetch` command below into an empty volume (`-v doska_fetch_test:/restore`)
proves that the key you kept opens what was sent. Then remove that volume (`docker volume rm doska_fetch_test`, the
copy in it is not encrypted) and take the private key off this computer.

A place belongs to one key: it keeps the key's fingerprint in `.doska-backups-key`. With another key nothing is sent or
removed there, and the board says so. For a new key give a new, empty folder (with its `.doska-backups`), and keep the
old key as long as you keep the old folder. A lower `PG_BACKUP_KEEP` removes the extra copies before the next send, which
also frees a full place. To stop, remove the three lines from `.env`, run
`docker compose --profile offsite rm -sf pgoffsite`, then `docker compose up -d`.

### Restore from the second place

On an empty computer you need the board's files, your `.env`, the private key and access to the place: the same folder,
or `offsite/id` and `offsite/known_hosts` (a new SSH key added on the other computer does as well). `fetch` takes the
newest copy and the attachment files into the `pgbackups` volume and asks for the key's passphrase; to take an older
copy, add its name (`fetch taskboard-YYYYMMDD-HHMMSS.dump`).

```bash
docker compose up -d --wait postgres      # not pgbackup: it would dump the empty board
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose run --rm --no-deps -v /path/to/doska-backup-secret.asc:/restore-key.asc:ro \
  -v doska_pgbackups:/restore pgoffsite fetch
```

Then load the dump as under [Backups](#backups) (without `prerestore`: there is nothing to keep), and put the attachment
files back with the `docker run … alpine` command there. With `deploy/compose.yaml` the data volume in that command is
`doska-data`.

## Coming from SQLite

Older versions kept the board in the file `taskboard.db`. This version runs on Postgres only and refuses to start
beside such a file while the database is empty; it changes and deletes nothing. Move the board with the last version that
has the transfer, the git tag `sqlite-last`:

If you have already started this version once, the database it created is in the way of the transfer. It is empty; remove
it before the first step: `docker compose down && docker volume rm doska_pgdata`. Never do that to a board you have
worked on.

1. `git checkout sqlite-last`
2. Follow "Postgres" in `docs/setup.md` of that version (`scripts/pg-import.sh check`, `dry`, `apply`) and check that the
   board is all there.
3. `git checkout master && docker compose up -d --build`. `taskboard.db` stays in the `taskboard-data` volume; keep it
   until you are sure.

The image published before 0.9.0 kept its file in the volume `doska-data`. The transfer works from the sources, on the
volume `taskboard-data`: stop the old board, clone the repository, copy the volume, then follow the steps above and stay
with the `compose.yaml` of the clone. The old volume is left as it was.

```bash
docker run --rm -v doska-data:/from:ro -v taskboard-data:/to alpine cp -a /from/. /to/
```

## Import from CSV

Settings → Workspace → Import brings issues over from a CSV file, up to 20 MB and 10,000 issues. A Jira export (Cloud
or Data Center) is recognised by its columns; any other table works through column mapping, where only the title is
required. Nothing is written until you confirm the preview, and the import is one transaction: it happens whole or not
at all.

- **Who.** Global administrators only, signed in personally. The shared token and agent tokens are refused; there is no
  MCP tool. A new project gives agents access to it, as any new project does.
- **The file is not stored.** The page sends it again on every step; reloading the page means choosing it again.
- **What is carried over:** title, description, type, status, priority, estimate, assignee, labels, due date, created,
  updated and resolved dates, parent or epic, comments, links and the fix version. Attachments are counted and listed
  by name, not carried. Work logs, change history and custom fields are not carried.
- **Text format** is "Jira" for a Jira export and "as is" for other tables; you can change it. Headings, bold, lists,
  links, code and quotes become markdown; `{code}` and `{noformat}` are kept unchanged; a table becomes a code block;
  italics become plain text; `{color}` is dropped; markup the board cannot show stays as text. `#12` and `@name` in the
  imported text do not become links or mentions.
- **Comments** come from every `Comment` column in the `date;author;text` form and are written in date order with their
  original time. The entry belongs to whoever ran the import; its first line names the source, the original author and
  date. A comment in another form is kept whole and listed; one over 64 KB is cut and listed.
- **Links** come from the `Inward issue link (Type)` and `Outward issue link (Type)` columns. Blocks, duplicates and
  relates to are restored; other types become "relates to" or are skipped, as you choose. A link named on both issues
  is created once. A link that an issue of an earlier import gains is listed with both keys and written to its history. A blocking cycle, mutual duplicates, or an issue that is neither in the file nor imported into this
  project before is listed.
- **Keys in text.** `PROJ-12` in descriptions and comments is rewritten to the key the issue gets on the board. A key
  that would open somebody else's issue is left as plain text. Code blocks and addresses are not touched.
- **Versions.** An issue has one version: the last `Fix Version/s` is taken, the others are listed. It is matched by
  name in the project; a missing one is created as unreleased; if the matching one is released, the issue gets none.
  Up to 200 new versions per file.
- **Sprints** are not carried over. You can add the name of an issue's last sprint as a label. No sprint is created.
- **Dates** are read in the time zone you pick. If a file fits both day-month and month-day, you have to choose.
- **Numbers.** `PROJ-123` stays `PROJ-123` when the project is new (or has never issued a number) and all keys share its
  prefix. Otherwise the original key is stored as an earlier key of the issue, unless its prefix is taken.
  A later file imported into such a project keeps a row's number when it is free; a taken one gets the next number and
  is listed in the preview with both keys. New issues always continue above the largest number used.
- **Repeating** the import into the same project skips issues already there, matched by the original key, including
  ones moved to another project since. A moved issue is not used as a parent or the end of a link. Skipped issues get
  no new comments; a link between a new issue and an earlier one is created.
- **Suspicious dates** are listed in the preview. A created, updated or resolved date in the future becomes the day of
  the import; a resolution date earlier than creation becomes the creation date; without a creation date the
  resolution date is used for it.
- **Limits.** Disabled users are not assigned. Up to 50 labels per issue and 500 new labels per file; the rest are
  listed.
- Transitions, WIP limits and DoR/DoD are not applied, and nobody is notified.
- **Cumulative flow is not back-filled:** the report shows a step on the day of the import. Velocity and closed sprints
  do not change.

## Versions and releases

A branch name starts with what the change means for the version. A pull request with another name fails the
`branch name` check.

| Branch | Before 1.0 | From 1.0 |
|---|---|---|
| `breaking/` | minor: 0.9.0 → 0.10.0 | major |
| `feature/` | patch: 0.9.0 → 0.9.1 | minor |
| `fix/` | patch | patch |
| `chore/` | no new version | no new version |

The next release is the last `vX.Y.Z` tag plus the highest change merged since. A merge from a branch without a
prefix, a squash merge and a commit made directly on master count as a fix; they are listed in the output.

```bash
scripts/version.sh            # the next release version
scripts/version.sh snapshot   # the version of a build of the working tree
```

**Release.** Set `release` in `internal/view/version.go` to the next version, write the release notes, merge, tag the
commit `vX.Y.Z`, push the tag and run `scripts/publish.sh`. It refuses a version lower than the computed one and runs
the tests unless `CHECKED` names the released commit.

**Snapshot.** Every commit after a release has the version `X.Y.Z-snapshot.<commits>.<sha7>`.
`scripts/snapshot.sh [commit]` builds `grinevr/doska:<version>-amd64` and `-arm64` locally from a clean clone of the
commit. `PUSH=1` publishes to Docker Hub: one image `<version>` for both platforms, and the tag `snapshot` moves to it
if the commit is the newest on master;
`latest` and released tags are not touched. Only a commit on origin/master is published, after its tests (or
`CHECKED=<sha>`). Snapshots are for trying things out, not for data you care about without a copy of it.

The version is in the menu under the avatar for those signed in, in `doska -version` and in the image label
`org.opencontainers.image.version`. A plain `docker compose up -d --build` does not see git: the board then shows the
last release with `+source` and the label is empty; `scripts/deploy.sh` passes the snapshot version. `go install …@vX.Y.Z` shows
`X.Y.Z`.

## Update

```bash
docker compose stop doska
docker compose run --rm --no-deps pgbackup once preupdate
git pull && docker compose up -d --build
```

`docker compose up` applies the database migrations before the board starts, so stop it and make the dump first: a
migration is undone only by restoring a dump. With the published image the last line is
`docker compose pull && docker compose up -d`. `scripts/deploy.sh` does all of it in one go. To undo an update, restore that dump (see Backups) and start the previous image: an older
image does not start on a newer schema. After `scripts/deploy.sh` that is
`docker tag doska:previous doska:local && docker compose up -d`. With the published image set `DOSKA_TAG` to the previous
version; the volumes of `deploy/compose.yaml` are `doska-data`, `doska_pgdata` and `doska_pgbackups`. A version from before
[database passwords](#database-passwords) were generated also needs the `compose.yaml` of that time.

### The default time zone is UTC

The image and both compose files used to set another zone. A board that ran with that default shows times and counts
days in UTC after the upgrade. To keep the former zone, set `TZ` in `.env` to its IANA name before `docker compose up`;
`docker compose exec postgres printenv TZ` on the running board prints it.

### Upgrading to the Git settings without scripts

The REST routes `GET/PUT/DELETE /api/v1/projects/{key}/git/github` and `PUT .../git/github/repos/{id}` are gone:
repositories are under `.../git/repos`, the token under `/api/v1/git/servers/{server}/token`.

### Upgrading to agent tokens

- **Everyone signs in again once**: the login key is no longer derived from `TASKBOARD_TOKEN`.
- **Set the password of the `owner` account first** (`DOSKA_ADMIN_PASSWORD` or `doska -set-password owner`): the login form no longer
  takes the shared token with an empty username.
- **A board without any token is no longer open**: sign in, or use a token, also on `127.0.0.1`.
- The shared token keeps working: an unset `TASKBOARD_SHARED_TOKEN_MODE` is `warn` on an existing database. A `.env` or
  compose file that says `on` still says `on`.

### Go and base images

The Go patch version and the base images are pinned by digest. `docker exec doska /doska -version` shows the Go of the
running image. To update, change in one commit: both `FROM` lines in `Dockerfile` (digest:
`docker buildx imagetools inspect <image>`) and `toolchain` in `go.mod`. `scripts/deploy.sh` and `scripts/publish.sh`
first run `scripts/vulncheck.sh`; it stops them when a reachable vulnerability is found (exit 3) or when the check
could not run, for instance without network (exit 2).
