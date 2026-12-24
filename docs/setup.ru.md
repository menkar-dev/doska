[English](setup.md) · **Русский**

# Настройка и эксплуатация

## Настройки

Настройки лежат в `.env` рядом с `compose.yaml`, полный список - в `.env.example`. Чаще всего нужны эти:

| Ключ | По умолчанию | Что значит |
|---|---|---|
| `TASKBOARD_TOKEN` | нет, обязателен | общий токен, не короче 16 символов; им же подписаны входы в браузере |
| `TASKBOARD_SHARED_TOKEN_MODE` | `on` | `on`, `warn` (принимать и писать в лог), `off` (только личные токены) |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | имена, на которые отвечает доска |
| `TRUST_FORWARDED_PROTO` | `false` | `true` - только за своим TLS-прокси |
| `DATABASE_URL` | пусто | пусто - SQLite, задан - Postgres |
| `BACKUP_KEEP` | `14` | сколько суточных снимков хранить |
| `ATTACH_MAX_MB` | `10` | предел одного вложения |

Применить изменения: `docker compose up -d`.

## Доступ

- **Браузер**: имя оставьте пустым, вместо пароля введите `TASKBOARD_TOKEN`, затем задайте пароль учётной записи
  `owner`: `printf '%s' 'ваш пароль' | docker exec -i doska /doska -set-password owner`.
- **Агенты**: каждому - личный токен в «Настройки → Пользователи → Агенты → Токены» или командой
  `docker exec doska /doska -token-for ИМЯ`. Токен показывается один раз. Затем дайте агенту роль в его проектах.
- Когда свой токен есть у всех, поставьте `TASKBOARD_SHARED_TOKEN_MODE=off`. `TASKBOARD_TOKEN` из `.env` не убирайте:
  им подписаны входы в браузере.
- **Внешний вход**: личность привязывается к человеку явно, в «Настройки → Пользователи → Внешние входы»; по имени
  никого не сопоставляют.
- **Сохранённые фильтры**: участник (и агент) видит чужой фильтр, только если названные в нём версии и задачи ему
  видны, а `text`, `title`, `description` и `assignee` — только вместе с видимым `project =`.

## Резервные копии

SQLite раз в сутки копируется в `/data/backups` тома `taskboard-data`. Снять копию сейчас:
`docker exec doska /doska -snapshot`. Копии лежат на том же диске, что и доска, поэтому регулярно уносите их:

```bash
docker cp doska:/data/backups ./doska-backups
```

Восстановление: остановить доску, положить снимок на место базы, удалить старые файлы журнала:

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

Одной команде хватает SQLite. Перенести доску в Postgres (нужен Docker Compose 2.20 или новее):

1. `scripts/pg-import.sh check` - репетиция переноса на копии.
2. Задать в `.env` `POSTGRES_PASSWORD`, `TASKBOARD_APP_PASSWORD` и `MIGRATE_DATABASE_URL`, но пока без `DATABASE_URL`.
   Запустить `scripts/pg-import.sh dry`.
3. `docker compose stop doska`, затем `scripts/pg-import.sh apply`.
4. Задать `DATABASE_URL` и `COMPOSE_PROFILES=pg`, затем `docker compose up -d`.

Вернуться: убрать оба ключа, выполнить `docker compose run --rm --no-deps doska -back-to-sqlite` и
`docker compose up -d doska`. Записанное за это время в Postgres обратно не переносится.

Сервис `pgbackup` снимает дамп раз в сутки, `scripts/pg-restore-check.sh` проверяет, что последний восстанавливается.
Вложения остаются в томе `taskboard-data` и в дамп не входят.

База должна быть в UTF-8 с локалью, которая знает регистр: в `compose.yaml` это уже настроено.

Восстановление дампа заменяет базу целиком:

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

Откатить неудачный `scripts/deploy.sh`: так же восстановить его `predeploy-*.dump`, но перед последней командой
выполнить `docker tag doska:previous doska:local`.

## Обновление

```bash
git pull && docker compose up -d --build
```

Миграции базы идут при старте, перед ними доска сама снимает копию. На Postgres используйте `scripts/deploy.sh`: он снимет
дамп, накатит миграции и только потом заменит контейнер.
