**English** · [Русский](setup.ru.md)

# Setup and operation

## Settings

Settings live in `.env` next to `compose.yaml`; `.env.example` is the template. The ones you are likely to need:

| Key | Default | Meaning |
|---|---|---|
| `TASKBOARD_TOKEN` | none, required | shared token, at least 16 characters; it also signs browser sessions |
| `DOSKA_ADMIN_PASSWORD` | empty | first password of the `owner` account, at least 12 characters; ignored once a password is set. A shorter one stops the start: the reason is in `docker compose logs` |
| `TASKBOARD_SHARED_TOKEN_MODE` | `on` | `on`, `warn` (accept and log), `off` (personal tokens only) |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | host names the board answers to |
| `HTTPS_ONLY` | `false` | `true`: from outside the board is reached over https only, see below |
| `TRUSTED_PROXIES` | empty | addresses and networks of your proxy; only its `X-Forwarded-For` is read |
| `TASKBOARD_HEALTH_SECRET` | empty | secret for `/healthz`, only for external monitoring |
| `DATABASE_URL` | empty | empty: SQLite; set: Postgres |
| `PG_BACKUP_KEEP` | `14` | Postgres only: how many daily dumps to keep |

Apply changes with `docker compose up -d`.

The board also reads the variables below. `compose.yaml` does not pass them from `.env`: add the ones you need to
the `environment` of the `doska` service.

| Variable | Default | Meaning |
|---|---|---|
| `DOSKA_ADMIN_PASSWORD` | empty | sets the password of the `owner` account at start, if it has none |
| `DOSKA_DEMO` | `on` | `off`: a new board gets no demo project |
| `BACKUP_KEEP` | `14` | how many daily SQLite snapshots to keep |
| `ATTACH_MAX_MB` | `10` | size limit of one attachment, 1–1024 |
| `ATTACH_TOTAL_MB` | `2048` | size limit of all attachments, `0`: no limit |
| `TRUST_FORWARDED_PROTO` | `false` | `true` only behind your own TLS proxy (without `HTTPS_ONLY`) |

## Access

- **Browser**: sign in as `owner` with `DOSKA_ADMIN_PASSWORD` from `.env`; after the first start you may delete that line.
  Change the password on the page of your account. The first password, and a forgotten one, is set only on the computer
  where the board runs: `echo 'your password' | docker exec -i doska /doska -set-password owner` (without Docker:
  `./doska -set-password owner` with the board's `DB_PATH` or `DATABASE_URL`). While the owner has no password, an empty
  username and `TASKBOARD_TOKEN` open the board as the owner, so set it before you give the token to agents.
  In `cmd.exe` leave the quotes out: there they become a part of the password. A board without `TASKBOARD_TOKEN` changes
  the owner's password only this way.
- **Agents**: give each one a personal token in Settings → Users → Agents → Tokens, or run
  `docker exec doska /doska -token-for NAME`. The token is shown once. Then give the agent a role in its projects.
- **Shared token**: a write is signed with `author`, and only with a name from Settings → Users → Agents; an unknown
  name is refused and creates nothing. Add agents there and give them a pool role (`dev`, `review`, `qa`, …): an agent
  then takes a free name before its first write with the MCP tool `claim_agent` (or `POST /api/v1/agents/claim`),
  returns it with `release_agent`, and each write under the name extends a term that has not ended yet (60 minutes, set on
  the same page). Role filters of reports (`view=`, `role=`) expect the pool roles to be exactly `dev`, `review`, `qa`.
  Without a pool, agents keep signing with their own names. The same check applies on a board run without a token.
- **Cleaning up agents**: on the same page, filter by inactivity, select agents, then merge them into one (the other
  names become its aliases) or remove them from the directory. History and comments are not rewritten.
- **Upgrading**: existing agents keep writing; scripts that signed with a new name each time need an agent added first.
- When every agent has its own token, set `TASKBOARD_SHARED_TOKEN_MODE=off`. Keep `TASKBOARD_TOKEN` in `.env`: browser
  sessions are signed with it.
- **External sign-in**: an identity is linked to a person explicitly, in Settings → Users → Sign-in links; users are
  never matched by name.
- **Saved filters**: a member (or an agent) sees someone else's filter only if the versions and issues it names are
  visible to them, and `text`, `title`, `description` or `assignee` only next to a visible `project =`.

Without signing in the board serves only the sign-in page. A session ends after 7 days without requests and lasts 30
days at most. A new password needs 8 characters, 12 for an administrator and the owner (also
`DOSKA_ADMIN_PASSWORD`: while the owner has no password, a shorter one stops the start with an error); existing passwords keep working. Changing or resetting a password revokes the
person's personal tokens unless you untick the box (`-keep-tokens` with `-set-password`).

Failed sign-ins and wrong tokens are rate limited per address (IPv6: per /64) and per username. Correct credentials
do not use up the limit; under continuous guessing a password sign-in may answer 429 for a while.

`/healthz` answers `ok` or `degraded` to a request with the `X-Health-Secret` header, otherwise 404. Without
`TASKBOARD_HEALTH_SECRET` a random secret is created at start, and only the container's own check
(`docker exec doska /doska -health`) can use it.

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
    location / {
        proxy_pass http://127.0.0.1:8095;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_buffering off;
    }
}
```

Publish only the proxy and keep the board's port on `127.0.0.1`.

## Launching agents from issues

The board can ask a program on your computer (the *runner*) to start an agent when you assign an issue to it or press
**Launch**. Off by default, per project:

1. The `owner` account needs a password (Access, above). Nobody launches without it.
2. Settings → the project → **Agent launch**: turn it on, choose how many launches may run at a time.
3. **Connect a runner** there and copy its token (shown once). The token only takes launches of that project and reports
   on them; revoke it on the same page.
4. On the computer with your agents install the runner, `doska-runner`, run `doska-runner login` and paste the token and a token of an agent, then
   `doska-runner add KEY FOLDER` and `doska-runner run`. Step by step: [runner.md](runner.md).

Only the owner launches, and the administrators the owner allows there (**Who can launch**), and only from the browser: a change made through MCP, the API or by an agent
itself starts nothing. The runner connects to the board, so no port is opened on the computer. When the board is on
another machine, put it behind TLS (above). States, limits and the runner's protocol: [agent-launch.md](agent-launch.md).

## Backups

SQLite is copied once a day to `/data/backups` in the `taskboard-data` volume. Take one now with
`docker exec doska /doska -snapshot`. The copies are on the same disk as the board, so move them elsewhere regularly:

```bash
docker cp doska:/data/backups ./doska-backups
```

To restore, stop the board, put the snapshot in place and delete the old journal files:

```bash
docker compose stop
docker run --rm -v taskboard-data:/data alpine sh -c '
  cp /data/taskboard.db /data/taskboard.db.before-restore &&
  cp /data/backups/taskboard-YYYYMMDD-HHMMSS.db /data/taskboard.db &&
  rm -f /data/taskboard.db-wal /data/taskboard.db-shm &&
  { cp -n /data/backups/taskboard-YYYYMMDD-HHMMSS.files/* /data/attachments/ 2>/dev/null || true; } &&
  chown -R 65532:65532 /data/taskboard.db /data/attachments'
docker compose start
```

After a restore the board stops unfinished agent launches and revokes the runner tokens: connect the runners again and
choose again who can launch. The board recognizes its own snapshots. If you put back a copy made in another way (a volume
snapshot, a copied file), run `docker compose run --rm --no-deps doska -restored` before the start.

**If you forget it, the board cannot tell**: launches that were waiting in the copy start agents again, and runner tokens
you revoked after the copy was made work again. Stop the board, run the command and start it; what the runners have
already started has to be stopped on their computers.

## Postgres

SQLite is enough for one team. To move an existing board to Postgres (Docker Compose 2.20 or newer):

1. `scripts/pg-import.sh check` rehearses the move on a copy.
2. Set `POSTGRES_PASSWORD`, `TASKBOARD_APP_PASSWORD` and `MIGRATE_DATABASE_URL` in `.env`, but not `DATABASE_URL` yet.
   Run `scripts/pg-import.sh dry`.
3. `docker compose stop doska`, then `scripts/pg-import.sh apply`.
4. Set `DATABASE_URL` and `COMPOSE_PROFILES=pg`, then `docker compose up -d`.

To go back, remove both keys, run `docker compose run --rm --no-deps doska -back-to-sqlite` and
`docker compose up -d doska`. Anything written to Postgres in the meantime is not copied back.

The `pgbackup` service makes a daily dump; `scripts/pg-restore-check.sh` proves that the last one can be restored.
Attachments stay in the `taskboard-data` volume and are not part of the dump.

Restoring a dump replaces the whole database:

```bash
export COMPOSE_PROFILES=pg
docker compose stop doska
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'DROP DATABASE taskboard WITH (FORCE)' -c 'CREATE DATABASE taskboard' \
  -c 'REVOKE TEMPORARY ON DATABASE taskboard FROM PUBLIC'
docker compose run --rm --no-deps --entrypoint pg_restore pgbackup \
  -h postgres -U taskboard_owner -d taskboard --no-owner --exit-on-error --single-transaction \
  /backups/taskboard-YYYYMMDD-HHMMSS.dump
docker compose up -d doska
```

Here too the runner tokens have to be issued again; the board notices a restored dump by itself. The same happens after
the move from SQLite to Postgres and back.

To undo a failed `scripts/deploy.sh`, restore its `predeploy-*.dump` the same way, but run
`docker tag doska:previous doska:local` before the last command.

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

## Update

```bash
git pull && docker compose up -d --build
```

Database migrations run on start, and the board takes a snapshot before them. On Postgres use `scripts/deploy.sh`: it
makes a dump, migrates and only then replaces the container.

### Go and base images

The Go patch version and the base images are pinned by digest. `docker exec doska /doska -version` shows the Go of the
running image. To update, change in one commit: both `FROM` lines in `Dockerfile` (digest:
`docker buildx imagetools inspect <image>`) and `toolchain` in `go.mod`. `scripts/deploy.sh` and `scripts/publish.sh`
first run `scripts/vulncheck.sh`; it stops them when a reachable vulnerability is found (exit 3) or when the check
could not run, for instance without network (exit 2).
