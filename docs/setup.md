**English** · [Русский](setup.ru.md)

# Setup and operation

## Settings

Settings live in `.env` next to `compose.yaml`; `.env.example` lists them all. The ones you are likely to need:

| Key | Default | Meaning |
|---|---|---|
| `TASKBOARD_TOKEN` | none, required | shared token, at least 16 characters; it also signs browser sessions |
| `DOSKA_ADMIN_PASSWORD` | empty | first password of the `owner` account, at least 12 characters; ignored once a password is set. A shorter one stops the start: the reason is in `docker compose logs` |
| `TASKBOARD_SHARED_TOKEN_MODE` | `on` | `on`, `warn` (accept and log), `off` (personal tokens only) |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | host names the board answers to |
| `HTTPS_ONLY` | `false` | `true`: from outside the board is reached over https only, see below |
| `TRUSTED_PROXIES` | empty | addresses and networks of your proxy; only its `X-Forwarded-For` is read |
| `TRUST_FORWARDED_PROTO` | `false` | `true` only behind your own TLS proxy (without `HTTPS_ONLY`) |
| `TASKBOARD_HEALTH_SECRET` | empty | secret for `/healthz`, only for external monitoring |
| `DATABASE_URL` | empty | empty: SQLite; set: Postgres |
| `BACKUP_KEEP` | `14` | how many daily snapshots to keep |
| `ATTACH_MAX_MB` | `10` | size limit of one attachment |

Apply changes with `docker compose up -d`.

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
