[English](setup.md) · **Русский**

# Настройка и эксплуатация

## Настройки

Настройки лежат в `.env` рядом с `compose.yaml`, полный список - в `.env.example`. Чаще всего нужны эти:

| Ключ | По умолчанию | Что значит |
|---|---|---|
| `TASKBOARD_TOKEN` | нет, обязателен | общий токен, не короче 16 символов; им же подписаны входы в браузере |
| `TASKBOARD_SHARED_TOKEN_MODE` | `on` | `on`, `warn` (принимать и писать в лог), `off` (только личные токены) |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | имена, на которые отвечает доска |
| `HTTPS_ONLY` | `false` | `true` - снаружи доска только по https, см. ниже |
| `TRUSTED_PROXIES` | пусто | адреса и сети вашего прокси; `X-Forwarded-For` читается только от него |
| `TRUST_FORWARDED_PROTO` | `false` | `true` - только за своим TLS-прокси (без `HTTPS_ONLY`) |
| `TASKBOARD_HEALTH_SECRET` | пусто | секрет для `/healthz`, нужен только внешнему мониторингу |
| `DATABASE_URL` | пусто | пусто - SQLite, задан - Postgres |
| `BACKUP_KEEP` | `14` | сколько суточных снимков хранить |
| `ATTACH_MAX_MB` | `10` | предел одного вложения |

Применить изменения: `docker compose up -d`.

## Доступ

- **Браузер**: имя оставьте пустым, вместо пароля введите `TASKBOARD_TOKEN`, затем задайте пароль учётной записи
  `owner`: `printf '%s' 'ваш пароль' | docker exec -i doska /doska -set-password owner`.
- **Агенты**: каждому - личный токен в «Настройки → Пользователи → Агенты → Токены» или командой
  `docker exec doska /doska -token-for ИМЯ`. Токен показывается один раз. Затем дайте агенту роль в его проектах.
- **Общий токен**: запись подписывается `author`, и только именем из «Настройки → Пользователи → Агенты»; неизвестное
  имя отклоняется и никого не заводит. Добавьте там агентов и дайте им роль в пуле (`dev`, `review`, `qa`, …): тогда
  агент перед первой записью берёт свободное имя MCP-инструментом `claim_agent` (или `POST /api/v1/agents/claim`),
  возвращает его `release_agent`, а каждая запись под именем продлевает ещё не вышедший срок (60 минут, задаётся на той же
  странице). Отборы отчётов по роли (`view=`, `role=`) ждут ролей пула ровно `dev`, `review`, `qa`. Без пула агенты
  подписываются своими именами, как раньше. Доска без токена проверяет подпись так же.
- **Чистка агентов**: там же — фильтр по простою, выбор агентов и объединение в одного (остальные имена становятся его
  псевдонимами) или удаление из справочника. История и комментарии не переписываются.
- **Обновление**: прежние агенты пишут как раньше; скриптам, которые подписывались новым именем, сначала заведите агента.
- Когда свой токен есть у всех, поставьте `TASKBOARD_SHARED_TOKEN_MODE=off`. `TASKBOARD_TOKEN` из `.env` не убирайте:
  им подписаны входы в браузере.
- **Внешний вход**: личность привязывается к человеку явно, в «Настройки → Пользователи → Внешние входы»; по имени
  никого не сопоставляют.
- **Сохранённые фильтры**: участник (и агент) видит чужой фильтр, только если названные в нём версии и задачи ему
  видны, а `text`, `title`, `description` и `assignee` — только вместе с видимым `project =`.

Без входа доска отдаёт только страницу входа. Вход гаснет через 7 дней без обращений и живёт не дольше 30 дней.
Новый пароль - от 8 знаков, администратору и владельцу - от 12 (это касается и `DOSKA_ADMIN_PASSWORD`: пока у владельца нет пароля, с более коротким доска не запустится);
прежние пароли действуют. Смена и сброс пароля отзывают личные токены человека, если не снять галочку (`-keep-tokens`
у `-set-password`).

Неудачные входы и неверные токены ограничены по адресу (IPv6 - по /64) и по логину. Верные учётные данные лимит не
тратят; при непрерывном переборе вход по паролю может временно отвечать 429.

`/healthz` отвечает `ok` или `degraded` на запрос с заголовком `X-Health-Secret`, иначе 404. Без
`TASKBOARD_HEALTH_SECRET` при старте создаётся случайный секрет, и им пользуется только проверка самого контейнера
(`docker exec doska /doska -health`).

## За TLS-прокси

```bash
# .env
ALLOWED_HOSTS=127.0.0.1:8095,localhost:8095,board.example.com
HTTPS_ONLY=true
TRUSTED_PROXIES=172.18.0.1
```

С `HTTPS_ONLY` cookie входа - `Secure` с префиксом `__Host-`, ответы несут HSTS, а войти можно только по https;
`localhost` и `127.0.0.1` работают по http, как раньше. После включения войдите заново.

`TRUSTED_PROXIES` - адрес, с которого прокси приходит в контейнер (у опубликованного порта Docker это шлюз сети
контейнера). Без него все клиенты делят один адрес и один лимит. Указывайте только сам прокси. Он должен передавать
`Host`, сам ставить `X-Forwarded-Proto` и дописывать `X-Forwarded-For`. Caddy делает это без настроек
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

Наружу публикуйте только прокси, порт самой доски оставьте на `127.0.0.1`.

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

## Импорт из CSV

«Настройки → Рабочее пространство → Импорт» переносит задачи из CSV-файла — до 20 МБ и 10 000 задач. Выгрузка Jira
(Cloud и Data Center) распознаётся по колонкам; любая другая таблица идёт через сопоставление, где обязательно только
название. До подтверждения предпросмотра ничего не пишется, а сам импорт — одна транзакция: либо весь, либо никакой.

- **Кто.** Только глобальный администратор от своего имени. Общий токен и токены агентов получают отказ, инструмента MCP
  нет. Новый проект открывает доступ агентам, как любой новый.
- **Файл не хранится.** Страница отправляет его заново на каждом шаге; после перезагрузки страницы файл выбирают снова.
- **Что переносится:** название, описание (текстом), тип, статус, приоритет, оценка, исполнитель, метки, срок, даты
  создания, обновления и решения, родитель или эпик. Комментарии, вложения, связи, версии и спринты не переносятся.
- **Даты** читаются в выбранном часовом поясе. Если файлу подходят и «день-месяц», и «месяц-день», выбирать вам.
- **Номера.** `PROJ-123` остаётся `PROJ-123`, когда проект новый (или ещё не выдавал номеров) и у всех ключей его
  префикс. Иначе исходный ключ становится прежним ключом задачи, если его префикс не занят.
- **Повторный** импорт того же файла в тот же проект пропускает уже заведённое.
- Переходы, WIP и DoR/DoD не применяются, уведомлений нет.
- **Cumulative flow задним числом не заполняется:** в отчёте будет ступенька в день импорта. Velocity и закрытые
  спринты не меняются.

## Обновление

```bash
git pull && docker compose up -d --build
```

Миграции базы идут при старте, перед ними доска сама снимает копию. На Postgres используйте `scripts/deploy.sh`: он снимет
дамп, накатит миграции и только потом заменит контейнер.

### Обновление Go и образов

Патч-версия Go и базовые образы закреплены по digest. Go работающего образа показывает
`docker exec doska /doska -version`. Обновление - одним коммитом: обе строки `FROM` в `Dockerfile` (digest:
`docker buildx imagetools inspect <образ>`) и `toolchain` в `go.mod`. `scripts/deploy.sh` и `scripts/publish.sh`
первым делом запускают `scripts/vulncheck.sh`: он останавливает их, когда найдена достижимая уязвимость (код 3) или
проверить не удалось, например без сети (код 2).
