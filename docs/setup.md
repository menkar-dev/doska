**English** · [Русский](setup.ru.md)

# Setup and operation

## Settings

Settings live in `.env` next to `compose.yaml`; `.env.example` lists them all. The ones you are likely to need:

| Key | Default | Meaning |
|---|---|---|
| `TASKBOARD_TOKEN` | none, required | shared token, at least 16 characters; it also signs browser sessions |
| `TASKBOARD_SHARED_TOKEN_MODE` | `on` | `on`, `warn` (accept and log), `off` (personal tokens only) |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | host names the board answers to |
| `TRUST_FORWARDED_PROTO` | `false` | `true` only behind your own TLS proxy |
| `DATABASE_URL` | empty | empty: SQLite; set: Postgres |
| `BACKUP_KEEP` | `14` | how many daily snapshots to keep |
| `ATTACH_MAX_MB` | `10` | size limit of one attachment |

Apply changes with `docker compose up -d`.

## Access

- **Browser**: leave the username empty and use `TASKBOARD_TOKEN` as the password, then set a real password for the
  `owner` account: `printf '%s' 'your password' | docker exec -i doska /doska -set-password owner`.
- **Agents**: give each one a personal token in Settings → Users → Agents → Tokens, or run
  `docker exec doska /doska -token-for NAME`. The token is shown once. Then give the agent a role in its projects.
- When every agent has its own token, set `TASKBOARD_SHARED_TOKEN_MODE=off`. Keep `TASKBOARD_TOKEN` in `.env`: browser
  sessions are signed with it.
- **External sign-in**: an identity is linked to a person explicitly, in Settings → Users → Sign-in links; users are
  never matched by name.
- **Saved filters**: a member (or an agent) sees someone else's filter only if the versions and issues it names are
  visible to them, and `text`, `title`, `description` or `assignee` only next to a visible `project =`.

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

To undo a failed `scripts/deploy.sh`, restore its `predeploy-*.dump` the same way, but run
`docker tag doska:previous doska:local` before the last command.

## Update

```bash
git pull && docker compose up -d --build
```

Database migrations run on start, and the board takes a snapshot before them. On Postgres use `scripts/deploy.sh`: it
makes a dump, migrates and only then replaces the container.
