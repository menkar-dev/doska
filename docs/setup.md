**English** · [Русский](setup.ru.md)

# Setup and operation

## Settings

All are optional. Put them in `.env` next to `compose.yaml` and run `docker compose up -d`.

| Key | Default | Meaning |
|---|---|---|
| `TASKBOARD_ISSUE_SECRET` | empty | the secret for [agent tokens](#agent-tokens), 32+ characters; empty: none are issued |
| `TASKBOARD_AGENT_TOKEN_MINUTES` | `60` | life of an unused agent token, 5–1440 |
| `TASKBOARD_TOKEN` | empty | shared token of older installations, 16+ characters |
| `TASKBOARD_SHARED_TOKEN_MODE` | see right | `on`, `warn` (accept and log), `off`. Unset: `warn` on a board older than agent tokens; `off` on a new one, with `HTTPS_ONLY`, or with an outside name in `ALLOWED_HOSTS` |
| `DOSKA_ADMIN_PASSWORD` | empty | first password of `owner`, 12+ characters; the board does not start with a shorter one |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | host names the board answers to |
| `TASKBOARD_SECRET_KEY` | empty | encrypts git tokens and [second step](#second-step-at-sign-in) secrets, 32+ characters; both need it |
| `SECOND_STEP` | `false` | `true`: people may turn on the second step |
| `PUBLIC_URL` | empty | address of the board, for single sign-on and the git hook script |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_NAME` | empty | [single sign-on](#single-sign-on) |
| `HTTPS_ONLY` | `false` | `true`: https only from outside ([TLS proxy](#behind-a-tls-proxy)) |
| `TRUSTED_PROXIES` | empty | addresses of your proxy; `X-Forwarded-For` is read only from them |
| `TASKBOARD_HEALTH_SECRET` | empty | lets a monitor read `/healthz` with the header `X-Health-Secret`, 16+ characters |
| `POSTGRES_PASSWORD`, `TASKBOARD_APP_PASSWORD` | generated | [database passwords](#database-passwords) of `taskboard_owner` and `taskboard_app` |
| `DATABASE_URL`, `MIGRATE_DATABASE_URL` | the `postgres` service | only to add connection parameters |
| `PG_BACKUP_KEEP` | `14` | daily dumps to keep |
| `BACKUP_STATE_FILE` | set by compose | empty in `.env`: no check of the last dump |
| `COMPOSE_PROFILES`, `BACKUP_SECOND_DIR`, `BACKUP_SECOND_SSH` | empty | [a second place for the copies](#a-second-place-for-the-copies) |
| `BACKUP_SECOND_SSH_PORT`, `BACKUP_SECOND_CONF` | `22`, `./offsite` | its SSH port; the folder with the keys |
| `SIMPLE_MAX_COLUMNS` | `8` | columns of a simple project, 5–30 |
| `DOSKA_EXTENSIONS` | `on` | `off`: no extension rule runs |
| `TZ` | `UTC` | time zone, an IANA name such as `Europe/Berlin` |

Add these to `environment` of the `doska` service, `compose.yaml` does not pass them from `.env`:

| Variable | Default | Meaning |
|---|---|---|
| `DOSKA_DEMO` | `on` | `off`: a new board gets no demo project |
| `BACKUP_KEEP` | `14` | days, plus one, before files of deleted attachments are removed; not less than `PG_BACKUP_KEEP` |
| `ATTACH_MAX_MB`, `ATTACH_TOTAL_MB` | `10`, `2048` | limit of one attachment (1–1024) and of all (`0`: none) |
| `TRUST_FORWARDED_PROTO` | `false` | `true` only behind your own TLS proxy, without `HTTPS_ONLY` |

## Database passwords

They are generated at the first start and kept in the volumes `secret-owner` and `secret-app`; a value in `.env` wins. If
a volume is lost or `.env` changes, `docker compose up -d` sets the new password in the database and keeps the data
(`docker compose logs pgowner`).

## Access

Set the first or a forgotten password on the computer of the board. In `cmd.exe` leave the quotes out.

```bash
echo 'PASSWORD' | docker exec -i doska /doska -set-password owner
```

- Until `owner` has a password nobody can sign in. A password has 8+ characters, 12+ for administrators and `owner`.
- A new password revokes the person's tokens; `-keep-tokens` or the unticked box keeps them.
- A session ends after 7 days without requests, and after 30 at most.
- Failed sign-ins are limited per address and username; under constant guessing a right password may get 429.
- Without Docker run `./doska` with the board's `DB_PATH` and `DATABASE_URL`, here and for the other `/doska` commands.

An agent needs a name in Settings → Users → Agents and a pool role (`dev`, `review`, `qa`, …). It uses an
[agent token](#agent-tokens), or a personal one: `docker exec doska /doska -token-for NAME`, shown once.

`docker exec doska /doska -health` checks the board without a secret.

## Permissions

A project role gives rights in the project. A scheme says which; a new board has one, the default:

| Right | Project owner (`administrator`) | Developer (`developer`) | Contributor (`contributor`) | Reporter (`reporter`) | Viewer (`viewer`) | Assignee | Author |
|---|---|---|---|---|---|---|---|
| `browse`: see issues, watch them | yes | yes | yes | yes | yes | | |
| `create` | yes | yes | yes | yes | | | |
| `edit` | yes | yes | | | | yes | yes |
| `transition` | yes | yes | | | | yes | yes |
| `comment` | yes | yes | yes | yes | | yes | yes |
| `take` a free issue, drop one's own | yes | yes | yes | | | yes | yes |
| `assign` | yes | yes | | | | | |
| `plan`: priority, value, dates, sprint, order, release, project | yes | yes | | | | | |
| `delete` others' comments and files | yes | | | | | | |
| `manage_sprints` | yes | | | | | | |
| `administer` | yes | | | | | | |

"Assignee" and "Author" are added to the role on one's own issues. The author's column needs `create` in the project.
A viewer who is assigned to an issue can edit, move, comment on and drop it.

Changing the scheme or roles of a project shows who gains and loses what before saving. Editing a scheme, choosing the
default one and changing a group apply at once.

## Custom fields and issue types

- The key of a field starts with `cf_`. The key and the type of a field never change.
- Over REST and MCP the values are in `fields` of an issue: `{"fields": {"cf_environment": "prod"}}`.
- The behaviour of an issue type (epic, issue, subtask) changes only while no issue has the type.

## Single sign-on

One OpenID Connect provider: Keycloak, Authentik, Google, Entra ID and others. Passwords keep working.

1. At the provider create a confidential web application with the redirect address
   `https://board.example.com/login/oidc/callback` and the scope `openid`.
2. Fill `.env` and run `docker compose up -d`. Both addresses must be https, except `localhost`; for Entra ID take the
   issuer of your tenant, `common` does not work.

   ```text
   PUBLIC_URL=https://board.example.com
   OIDC_ISSUER=https://id.example.com/realms/company
   OIDC_CLIENT_ID=doska
   OIDC_CLIENT_SECRET=...
   OIDC_NAME=Keycloak
   ```
3. Create the person's account. They press the new button and get an identifier; enter it in Settings → Users → Sign-in
   links. **Whoever owns the identifier gets the account**: take it from the person directly or from the provider.

`owner` signs in with the password only. Blocking a person at the provider leaves open sessions: disable them on the board
too. Errors are in `docker compose logs doska`, in the lines with `oidc:`.

## Second step at sign-in

Set `SECOND_STEP=true` and `TASKBOARD_SECRET_KEY` (`openssl rand -hex 32`, keep it with your backups) and restart. Everyone
turns it on on the account page and gets ten recovery codes. The server clock must be right within 30 seconds.

After five wrong codes in a row app codes are refused for 1 minute, then 5, 15 and 60; recovery codes still work. Agents'
tokens are not affected. Without `SECOND_STEP` those who have it are still asked, and can turn it off.

**A lost phone**, in this order:

1. Sign in with a recovery code, turn the second step off and on again.
2. No codes: another global administrator presses "Reset second step" in Settings → Users.
3. The owner or the only administrator: `docker exec doska /doska -reset-second-step owner`.

**A lost `TASKBOARD_SECRET_KEY`.** Put the former key back from your backup and restart. If it is gone, set a new one:
people sign in with a recovery code and set the second step up again, the others are reset as above.

## Agent tokens

Set `TASKBOARD_ISSUE_SECRET` (`openssl rand -hex 32`). It issues tokens only to agents with a pool role, never for a
person, `owner` or an administrator agent.

**Claude Code.** Put the secret in `~/.config/doska/issue.secret` (`chmod 600`) and run, on Windows from Git Bash;
`DOSKA_ROLE` is the pool role (`dev`):

```bash
DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh
```

**Scripts:** `TOKEN=$(scripts/agent-token.sh token lead)`.

**Without the scripts:**

```bash
# the secret goes in a header; -K - keeps it out of the process list
printf 'header = "X-Issue-Secret: %s"\n' "$SECRET" |
  curl -s -K - -H 'Content-Type: application/json' -d '{"role":"dev","card":"TSK-1"}' \
  http://127.0.0.1:8095/api/v1/agent-tokens
```

- A token works on `/api/` and `/mcp`, 24 hours at most. On 401 ask for a new one.
- It takes a free agent of the role: `card` prefers the one that held the card, `name` asks for one.
- `DELETE /api/v1/agent-tokens/self` revokes it. Changing the secret ends every token.
- The scripts keep the token in `~/.cache/doska` (`DOSKA_TOKEN_CACHE`), so sessions of one user and role share it and its
  name. A session that needs its own takes one with `claim_agent` and signs with `author`. Have an agent for each user and
  each claimed name, and one spare.

**Leaving the shared token**: keep the mode `warn` and move the clients. When Settings → Users → Shared token shows no new
requests, set `TASKBOARD_SHARED_TOKEN_MODE=off`.

## Tool sets for agents

Add `?tools=dev` to the address or send `X-Doska-Tools: dev`, and the agent lists only the tools of its role. This saves
context and is **not a permission**.

| Set | Tools | What is in it |
|---|---|---|
| `dev`, `review`, `designer` | 12 | read, search, move, comment, link, attach |
| `qa` | 13 | `dev` and `create_task` |
| `analyst` | 19 | `qa`, bulk edit, projects, labels, versions, sprints |
| `lead` | 46 | everyday work, without administration |
| `admin` | 37 | projects, workflows, settings, audit |
| `all` (default) | 71 | everything |

```bash
claude mcp add --transport http --scope user doska-dev "http://127.0.0.1:8095/mcp?tools=dev" --header "Authorization: Bearer <token>"
```

## Behind a TLS proxy

```bash
# .env
ALLOWED_HOSTS=127.0.0.1:8095,localhost:8095,board.example.com
HTTPS_ONLY=true
TRUSTED_PROXIES=172.18.0.1
```

`TRUSTED_PROXIES` is the address the proxy reaches the container from, usually the gateway of the container network, and
nothing else. Without it all clients share one sign-in limit. Everyone signs in again once. nginx:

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

Caddy: `respond /api/v1/agent-tokens 404`, then `reverse_proxy 127.0.0.1:8095`. Keep the board's port on `127.0.0.1`.

## Git: branches, commits, pull requests and tests in issues

The board reads GitHub every 5 minutes and shows what names an issue key (`ABC-12`). Git never changes a status.

1. Set `TASKBOARD_SECRET_KEY` (`openssl rand -hex 32`) and restart. After a change of the key enter the token again.
2. A global administrator sets one token: Settings → Workspace → **Git servers**. Make a
   [fine-grained token](https://github.com/settings/personal-access-tokens) with read access to **Contents**, **Pull
   requests**, **Actions** and **Commit statuses**. It covers the private repositories of one owner.
3. Project administrators add repositories: Settings → Project → Git.

**Give the token only repositories every project administrator may see**: any of them can add any repository it reads.

- Read are the first 300 branches, the newest 100 commits of a new branch, and pull requests from forks only by the owner,
  members and collaborators. An issue keeps the newest 20 commits and 20 pull requests.
- Search: `branch is not empty`, `branch ~ fix`, `pr = open`, `pr = merged`, `pr is empty`.
- Other servers and branches not pushed yet: download `doska-git.sh` in the Git settings and run it inside the repository.
  It adds local hooks and keeps yours; `sh doska-git.sh --remove` takes them out.

Agents can also be started from an issue: [runner.md](runner.md).

## Backups

`pgbackup` makes a daily dump and copies the attachments into the `pgbackups` volume. `scripts/pg-restore-check.sh` proves
that the last dump can be restored. When there is no good dump for 26 hours, administrators see a line on every page,
`/healthz` adds `backup: late` and the container is `unhealthy`.

The copies are on the disk of the board. Set up [a second place](#a-second-place-for-the-copies), or take them away
regularly. **Keep `.env` with them**: without `TASKBOARD_SECRET_KEY` the git tokens and second steps cannot be read.

```bash
docker compose cp pgbackup:/backups ./doska-pg-backups
```

**On a new computer** put `.env` back and bring the copies in, then go on with the restore and the attachments:

```bash
docker compose up -d --wait postgres pgbackup
# an empty schema brings the role of the board, a dump cannot be loaded without it
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose cp ./doska-pg-backups/. pgbackup:/backups/
```

**Restore** into a new database and check it. If a step fails, `DROP DATABASE taskboard_restore` and start over.

```bash
docker compose run --rm --no-deps pgbackup once prerestore   # what there is now
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'CREATE DATABASE taskboard_restore' -c 'REVOKE TEMPORARY ON DATABASE taskboard_restore FROM PUBLIC'
docker compose run --rm --no-deps --entrypoint pg_restore pgbackup \
  -h postgres -U taskboard_owner -d taskboard_restore --no-owner --exit-on-error --single-transaction \
  /backups/taskboard-YYYYMMDD-HHMMSS.dump
docker compose exec -T postgres psql -U taskboard_owner -d taskboard_restore -c 'SELECT count(*) FROM tasks'
```

Then swap the names:

```bash
docker compose stop doska pgbackup
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'ALTER DATABASE taskboard RENAME TO taskboard_old' -c 'ALTER DATABASE taskboard_restore RENAME TO taskboard'
docker compose up -d   # applies the migrations to a dump older than the image
# when the old database is no longer needed, before the next restore at the latest
docker compose exec -T postgres psql -U taskboard_owner -d postgres -c 'DROP DATABASE taskboard_old'
```

**Attachments**, if the `taskboard-data` volume is lost or the dump is older than two weeks (with `deploy/compose.yaml`
the volume is `doska-data`):

```bash
docker run --rm -v doska_pgbackups:/backups:ro -v taskboard-data:/data alpine sh -c '
  mkdir -p /data/attachments && cp -r /backups/attachments/. /data/attachments/ && chown 65532:65532 /data && chown -R 65532:65532 /data/attachments'
```

**After a restore** passwords, tokens, sessions and disabled users are as in the copy: revoke, change and disable again
what you did since. Connect the runners and choose who can launch again.

**A copy made in another way** (volume snapshot, copied files): run `docker compose run --rm --no-deps doska -restored`
before the start. Otherwise waiting launches start agents and revoked runner tokens work again. If you forgot, stop the
board, run it, start the board, and stop on the runners' computers what has started.

## A second place for the copies

The dumps and attachments go to a folder or over SSH, encrypted to your public key. **Keep the private key apart from the
board, in two copies**: the dumps hold everything, and are useless without it.

1. On your own computer make the key. Put `backup.pub.asc` into the folder `offsite/` next to `compose.yaml`.

   ```bash
   gpg --quick-gen-key "doska backup" default default never
   gpg --armor --output backup.pub.asc --export "doska backup"
   gpg --armor --output doska-backup-secret.asc --export-secret-keys "doska backup"
   ```

2. Prepare the place, one folder per board, with an empty file `.doska-backups`; without the file nothing is sent.

   - A folder: `touch /mnt/nas/doska/.doska-backups`. The service writes as `root`. After mounting the disk run
     `docker compose restart pgoffsite`.
   - SSH: make a key and add `offsite/id.pub` to `~/.ssh/authorized_keys` there, best as
     `restrict,command="internal-sftp" ssh-ed25519 …`. Another port: `ssh-keyscan -p PORT` and `BACKUP_SECOND_SSH_PORT`.

     ```bash
     ssh-keygen -t ed25519 -N "" -f offsite/id
     ssh-keyscan -t ed25519 nas.example > offsite/known_hosts   # compare the fingerprint with the server's
     ```

3. In `.env`, then `docker compose up -d`:

   ```bash
   COMPOSE_PROFILES=offsite
   BACKUP_SECOND_DIR=/mnt/nas/doska
   # or: BACKUP_SECOND_SSH=keeper@nas.example:doska-copies
   ```

4. Check: `docker compose exec pgoffsite bash /tools/pg-second.sh once`, then `docker compose logs pgoffsite`.
5. Try the `fetch` below into an empty volume (`-v doska_fetch_test:/restore`). Then remove the volume, its copy is not
   encrypted (`docker volume rm doska_fetch_test`), and take the private key off this computer.

The service sends what is missing every 10 minutes, keeps `PG_BACKUP_KEEP` dumps there and warns after 26 hours like the
daily backup (`second backup: late`). For a new key use a new, empty folder, and keep the old key as long as the old folder.
To stop, remove the lines from `.env`, run `docker compose --profile offsite rm -sf pgoffsite`, then
`docker compose up -d`.

### Restore from the second place

You need the board's files, `.env`, the private key and access to the place (the folder, or `offsite/` with an SSH key).

```bash
docker compose up -d --wait postgres      # not pgbackup: it would dump the empty board
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose run --rm --no-deps -v /path/to/doska-backup-secret.asc:/restore-key.asc:ro \
  -v doska_pgbackups:/restore pgoffsite fetch
```

For an older copy add its name: `fetch taskboard-YYYYMMDD-HHMMSS.dump`. Then restore as under [Backups](#backups), without
`prerestore`, with the attachments.

## Coming from SQLite

The last version that can move `taskboard.db` to Postgres is the git tag `sqlite-last`:

1. If you have already started this version, remove the empty database it made:
   `docker compose down && docker volume rm doska_pgdata`. **Never do that to a board you have worked on.**
2. `git checkout sqlite-last`
3. Follow "Postgres" in `docs/setup.md` of that version (`scripts/pg-import.sh check`, `dry`, `apply`) and check the board.
4. `git checkout master && docker compose up -d --build`. Keep `taskboard.db` in the `taskboard-data` volume until you are
   sure.

The image published before 0.9.0 kept the file in the volume `doska-data`. Stop the old board, clone the repository, copy
the volume, then follow the steps and stay with the `compose.yaml` of the clone:

```bash
docker run --rm -v doska-data:/from:ro -v taskboard-data:/to alpine cp -a /from/. /to/
```

## Import from CSV

Settings → Workspace → Import, for global administrators: up to 20 MB and 10,000 issues. A Jira export is recognised; for
another table map the columns. Nothing is written before you confirm the preview, which lists what cannot be carried.

- Not carried: attachments, work logs, history, custom fields, sprints.
- `PROJ-123` keeps its number in a project that has issued none, if all keys share its prefix. Otherwise it becomes an
  earlier key of the issue.
- Comments belong to whoever runs the import; their first line names the original author and date.
- Importing again into the same project skips the issues already there.
- Limits: 50 labels per issue, 500 new labels and 200 new versions per file, 64 KB per comment.

## Versions and releases

A branch name starts with what the change means for the version:

| Branch | Before 1.0 | From 1.0 |
|---|---|---|
| `breaking/` | minor: 0.9.0 → 0.10.0 | major |
| `feature/` | patch: 0.9.0 → 0.9.1 | minor |
| `fix/` | patch | patch |
| `chore/` | no new version | no new version |

`scripts/version.sh` prints the next version, `scripts/version.sh snapshot` that of the working tree.

- **Release:** set `release` in `internal/view/version.go`, write the release notes, merge, push the tag `vX.Y.Z`, run
  `scripts/publish.sh`.
- **Snapshot:** `scripts/snapshot.sh [commit]` builds the images; `PUSH=1` publishes a commit of origin/master and moves the
  tag `snapshot`.
- Publishing runs the tests unless `CHECKED` names the commit.

## Update

```bash
docker compose stop doska
docker compose run --rm --no-deps pgbackup once preupdate
git pull && docker compose up -d --build
```

With the published image the last line is `docker compose pull && docker compose up -d`. `scripts/deploy.sh` does all of it.

**To go back**, [restore](#backups) that dump and start the previous image; it does not start on a newer database.

- After `scripts/deploy.sh`: first `docker tag doska:previous doska:local`, then restore its `predeploy-*.dump`.
- With the published image: set `DOSKA_TAG` to the previous version.
- A version from before generated database passwords also needs its own `compose.yaml`.

### From a version before 0.9.0

- Set the password of `owner` before the update. Everyone signs in again once.
- A board without a token is no longer open, also on `127.0.0.1`.
- The time zone is UTC now. `docker compose exec postgres printenv TZ` prints the former one; put it into `TZ` in `.env`.
- REST `/api/v1/projects/{key}/git/github` is replaced by `.../git/repos`, and by `/api/v1/git/servers/{server}/token` for
  the token.

### Go and base images

They are pinned. Change in one commit both `FROM` lines in `Dockerfile` (digest:
`docker buildx imagetools inspect <image>`) and `toolchain` in `go.mod`. `scripts/deploy.sh` and `scripts/publish.sh` stop
if `scripts/vulncheck.sh` finds a reachable vulnerability (exit 3) or cannot check (exit 2).
