[English](setup.md) · **Русский**

# Настройка и эксплуатация

## Настройки

Все необязательны. Впишите нужные в `.env` рядом с `compose.yaml` и выполните `docker compose up -d`.

| Ключ | По умолчанию | Что значит |
|---|---|---|
| `TASKBOARD_ISSUE_SECRET` | пусто | секрет для [токенов агентов](#токены-агентов), от 32 символов; пусто: токены не выдаются |
| `TASKBOARD_AGENT_TOKEN_MINUTES` | `60` | сколько живёт токен агента без обращений, 5–1440 |
| `TASKBOARD_TOKEN` | пусто | общий токен прежних установок, от 16 символов |
| `TASKBOARD_SHARED_TOKEN_MODE` | см. справа | `on`, `warn` (принимать и писать в лог), `off`. Не задан: `warn` на доске старше токенов агентов; `off` на новой, с `HTTPS_ONLY` или с внешним именем в `ALLOWED_HOSTS` |
| `DOSKA_ADMIN_PASSWORD` | пусто | первый пароль `owner`, от 12 знаков; с более коротким доска не запустится |
| `ALLOWED_HOSTS` | `127.0.0.1:8095,localhost:8095` | имена, на которые отвечает доска |
| `TASKBOARD_SECRET_KEY` | пусто | шифрует токены git и секреты [второго шага](#второй-шаг-входа), от 32 символов; нужен для того и другого |
| `SECOND_STEP` | `false` | `true`: людям можно включать второй шаг |
| `PUBLIC_URL` | пусто | адрес доски для входа через SSO и скрипта git-хуков |
| `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_NAME` | пусто | [вход через SSO](#вход-через-sso) |
| `HTTPS_ONLY` | `false` | `true`: снаружи только https ([TLS-прокси](#за-tls-прокси)) |
| `TRUSTED_PROXIES` | пусто | адреса вашего прокси; `X-Forwarded-For` читается только от них |
| `TASKBOARD_HEALTH_SECRET` | пусто | позволяет мониторингу читать `/healthz` с заголовком `X-Health-Secret`, от 16 символов |
| `POSTGRES_PASSWORD`, `TASKBOARD_APP_PASSWORD` | создаются сами | [пароли базы](#пароли-базы) для `taskboard_owner` и `taskboard_app` |
| `DATABASE_URL`, `MIGRATE_DATABASE_URL` | сервис `postgres` | только чтобы добавить параметры соединения |
| `PG_BACKUP_KEEP` | `14` | сколько суточных дампов хранить |
| `BACKUP_STATE_FILE` | задаёт compose | пустое в `.env`: не проверять последний дамп |
| `COMPOSE_PROFILES`, `BACKUP_SECOND_DIR`, `BACKUP_SECOND_SSH` | пусто | [второе место для копий](#второе-место-для-копий) |
| `BACKUP_SECOND_SSH_PORT`, `BACKUP_SECOND_CONF` | `22`, `./offsite` | его порт SSH; папка с ключами |
| `SIMPLE_MAX_COLUMNS` | `8` | сколько колонок у простого проекта, 5–30 |
| `DOSKA_EXTENSIONS` | `on` | `off`: правила расширений не работают |
| `TZ` | `UTC` | часовой пояс, имя IANA, например `Europe/Berlin` |

Эти добавьте в `environment` сервиса `doska`, из `.env` их `compose.yaml` не передаёт:

| Переменная | По умолчанию | Что значит |
|---|---|---|
| `DOSKA_DEMO` | `on` | `off`: новая доска без демо-проекта |
| `BACKUP_KEEP` | `14` | через сколько дней, плюс один, убирать файлы удалённых вложений; не меньше `PG_BACKUP_KEEP` |
| `ATTACH_MAX_MB`, `ATTACH_TOTAL_MB` | `10`, `2048` | предел одного вложения (1–1024) и всех (`0`: без предела) |
| `TRUST_FORWARDED_PROTO` | `false` | `true` только за своим TLS-прокси, без `HTTPS_ONLY` |

## Пароли базы

Они создаются при первом запуске и лежат в томах `secret-owner` и `secret-app`; значение из `.env` главнее. Если том
потерян или `.env` изменён, `docker compose up -d` задаст новый пароль в базе и сохранит данные
(`docker compose logs pgowner`).

## Доступ

Первый или забытый пароль задаётся на компьютере доски. В `cmd.exe` пишите его без кавычек.

```bash
echo 'PASSWORD' | docker exec -i doska /doska -set-password owner
```

- Пока у `owner` нет пароля, войти не может никто. В пароле от 8 знаков, у администраторов и `owner` от 12.
- Новый пароль отзывает токены человека; `-keep-tokens` или снятая галочка их оставляет.
- Вход гаснет через 7 дней без обращений и не позже чем через 30.
- Неудачные входы ограничены по адресу и логину; при постоянном переборе и верный пароль может получать 429.
- Без Docker запускайте `./doska` с `DB_PATH` и `DATABASE_URL` доски, здесь и для остальных команд `/doska`.

Агенту нужны имя в «Настройки → Пользователи → Агенты» и роль в пуле (`dev`, `review`, `qa`, …). Он работает с
[токеном агента](#токены-агентов) или с личным: `docker exec doska /doska -token-for ИМЯ`, показывается один раз.

`docker exec doska /doska -health` проверяет доску без секрета.

## Права

Роль в проекте даёт права в нём. Какие именно, говорит схема; у новой доски она одна, по умолчанию:

| Право | Project owner (`administrator`) | Developer (`developer`) | Contributor (`contributor`) | Reporter (`reporter`) | Viewer (`viewer`) | Исполнитель задачи | Автор задачи |
|---|---|---|---|---|---|---|---|
| `browse`: видеть задачи, подписываться | да | да | да | да | да | | |
| `create` | да | да | да | да | | | |
| `edit` | да | да | | | | да | да |
| `transition` | да | да | | | | да | да |
| `comment` | да | да | да | да | | да | да |
| `take`: взять свободную, снять себя | да | да | да | | | да | да |
| `assign` | да | да | | | | | |
| `plan`: приоритет, ценность, даты, спринт, порядок, релиз, проект | да | да | | | | | |
| `delete`: чужие комментарии и файлы | да | | | | | | |
| `manage_sprints` | да | | | | | | |
| `administer` | да | | | | | | |

«Исполнитель» и «Автор» добавляются к роли на своих задачах. Столбец автора действует, если в проекте есть `create`.
Viewer, назначенный на задачу, может править её, переводить, комментировать и снять себя.

При смене схемы или ролей проекта до сохранения видно, кто что получит и потеряет. Правка схемы, выбор схемы по умолчанию и
изменение группы действуют сразу.

## Свои поля и типы задач

- Ключ поля начинается с `cf_`. Ключ и тип поля не меняются никогда.
- В REST и MCP значения лежат в `fields` задачи: `{"fields": {"cf_environment": "prod"}}`.
- Поведение типа задачи (эпик, задача, подзадача) меняется, только пока задач этого типа нет.

## Вход через SSO

Один провайдер OpenID Connect: Keycloak, Authentik, Google, Entra ID и другие. Вход по паролю остаётся.

1. У провайдера заведите конфиденциальное веб-приложение с адресом возврата
   `https://board.example.com/login/oidc/callback` и scope `openid`.
2. Заполните `.env` и выполните `docker compose up -d`. Оба адреса только https, кроме `localhost`; для Entra ID нужен
   адрес вашего каталога, `common` не подойдёт.

   ```text
   PUBLIC_URL=https://board.example.com
   OIDC_ISSUER=https://id.example.com/realms/company
   OIDC_CLIENT_ID=doska
   OIDC_CLIENT_SECRET=...
   OIDC_NAME=Keycloak
   ```
3. Заведите человеку учётную запись. Он нажимает новую кнопку и получает идентификатор; внесите его в «Настройки →
   Пользователи → Внешние входы». **Кому принадлежит идентификатор, тот и получит учётную запись**: берите его у самого
   человека или у провайдера.

`owner` входит только по паролю. Блокировка у провайдера не закрывает открытые входы: отключите человека и на доске. Ошибки
видны в `docker compose logs doska`, в строках с `oidc:`.

## Второй шаг входа

Задайте `SECOND_STEP=true` и `TASKBOARD_SECRET_KEY` (`openssl rand -hex 32`, храните вместе с копиями) и перезапустите.
Каждый включает шаг на странице профиля и получает десять кодов восстановления. Часы сервера должны идти верно, с точностью
до 30 секунд.

После пяти неверных кодов подряд коды из приложения не принимаются 1 минуту, затем 5, 15 и 60; коды восстановления
работают. Токенов агентов это не касается. Если убрать `SECOND_STEP`, у включивших код по-прежнему спрашивается, но они
могут его отключить.

**Потерян телефон**, по порядку:

1. Войдите с кодом восстановления, отключите второй шаг и включите заново.
2. Кодов нет: другой глобальный администратор нажимает «Сбросить второй шаг» в «Настройки → Пользователи».
3. Владелец или единственный администратор: `docker exec doska /doska -reset-second-step owner`.

**Потерян `TASKBOARD_SECRET_KEY`.** Верните прежний ключ из копии и перезапустите. Если его нет, задайте новый: люди войдут
с кодом восстановления и настроят второй шаг заново, остальным сбросьте его, как выше.

## Токены агентов

Задайте `TASKBOARD_ISSUE_SECRET` (`openssl rand -hex 32`). По нему выдаются токены только агентам с ролью в пуле: человеку,
`owner` и агенту-администратору - никогда.

**Claude Code.** Положите секрет в `~/.config/doska/issue.secret` (`chmod 600`) и выполните, на Windows из Git Bash;
`DOSKA_ROLE` задаёт роль пула (`dev`):

```bash
DOSKA_ISSUE_SECRET_FILE=~/.config/doska/issue.secret scripts/claude-setup.sh
```

**Скрипты:** `TOKEN=$(scripts/agent-token.sh token lead)`.

**Без этих скриптов:**

```bash
# секрет идёт заголовком; -K - не показывает его в списке процессов
printf 'header = "X-Issue-Secret: %s"\n' "$SECRET" |
  curl -s -K - -H 'Content-Type: application/json' -d '{"role":"dev","card":"TSK-1"}' \
  http://127.0.0.1:8095/api/v1/agent-tokens
```

- Токен работает с `/api/` и `/mcp`, не дольше 24 часов. На 401 получите новый.
- Он занимает свободного агента роли: `card` предпочитает того, кто держал карточку, `name` просит конкретного.
- `DELETE /api/v1/agent-tokens/self` отзывает его. Смена секрета гасит все токены.
- Скрипты хранят токен в `~/.cache/doska` (`DOSKA_TOKEN_CACHE`), поэтому сессии одного пользователя с одной ролью делят его
  и его имя. Сессия, которой нужно своё имя, берёт его через `claim_agent` и подписывает `author`. Заведите по агенту на
  каждого пользователя и каждое взятое имя и один запасной.

**Отказ от общего токена**: оставьте режим `warn` и переведите клиентов. Когда в «Настройки → Пользователи → Общий токен» не
станет новых запросов, поставьте `TASKBOARD_SHARED_TOKEN_MODE=off`.

## Наборы инструментов для агентов

Добавьте `?tools=dev` к адресу или пришлите `X-Doska-Tools: dev`, и агент увидит только инструменты своей роли. Это экономит
контекст, но **прав не ограничивает**.

| Набор | Инструментов | Что внутри |
|---|---|---|
| `dev`, `review`, `designer` | 12 | чтение, поиск, перевод, комментарии, связи, вложения |
| `qa` | 13 | `dev` и `create_task` |
| `analyst` | 19 | `qa`, массовая правка, проекты, метки, версии, спринты |
| `lead` | 46 | повседневная работа без администрирования |
| `admin` | 37 | проекты, процессы, настройки, аудит |
| `all` (по умолчанию) | 71 | всё |

```bash
claude mcp add --transport http --scope user doska-dev "http://127.0.0.1:8095/mcp?tools=dev" --header "Authorization: Bearer <token>"
```

## За TLS-прокси

```bash
# .env
ALLOWED_HOSTS=127.0.0.1:8095,localhost:8095,board.example.com
HTTPS_ONLY=true
TRUSTED_PROXIES=172.18.0.1
```

`TRUSTED_PROXIES` - адрес, с которого прокси приходит в контейнер, обычно шлюз сети контейнера, и ничего больше. Без него
все клиенты делят один лимит попыток входа. Всем придётся один раз войти заново. nginx:

```nginx
server {
    listen 443 ssl;
    server_name board.example.com;
    ssl_certificate     /etc/ssl/board.crt;
    ssl_certificate_key /etc/ssl/board.key;
    location = /healthz { return 404; }
    # токены агентов выдаются только внутри; /api/v1/agent-tokens/self агентам открыт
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

Caddy: `respond /api/v1/agent-tokens 404`, затем `reverse_proxy 127.0.0.1:8095`. Порт доски оставьте на `127.0.0.1`.

## Git: ветки, коммиты, pull request и тесты в задачах

Доска читает GitHub раз в 5 минут и показывает в задаче всё, где назван её ключ (`ABC-12`). Статус задачи git не меняет.

1. Задайте `TASKBOARD_SECRET_KEY` (`openssl rand -hex 32`) и перезапустите. После смены ключа введите токен заново.
2. Глобальный администратор задаёт один токен: «Настройки → Рабочее пространство → **Серверы git**». Сделайте
   [fine-grained token](https://github.com/settings/personal-access-tokens) с правом чтения **Contents**, **Pull
   requests**, **Actions** и **Commit statuses**. Он открывает закрытые репозитории одного владельца.
3. Администраторы проектов добавляют репозитории: «Настройки → Проект → Git».

**Давайте токену только те репозитории, которые можно видеть всем администраторам проектов**: любой из них может добавить
любой доступный токену.

- Читаются первые 300 веток, 100 новейших коммитов новой ветки, а pull request из форков - только от владельца, участников
  и коллабораторов. У задачи остаются 20 новейших коммитов и 20 pull request.
- Поиск: `branch is not empty`, `branch ~ fix`, `pr = open`, `pr = merged`, `pr is empty`.
- Другие серверы и неотправленные ветки: скачайте `doska-git.sh` в настройках Git и запустите в папке репозитория. Он
  добавит локальные хуки и сохранит ваши; `sh doska-git.sh --remove` их снимет.

Агента можно и запустить прямо из задачи: [runner.ru.md](runner.ru.md).

## Резервные копии

`pgbackup` раз в сутки снимает дамп и копирует вложения в том `pgbackups`. `scripts/pg-restore-check.sh` проверяет, что
последний дамп восстанавливается. Если удачного дампа нет 26 часов, администраторы видят строку на каждой странице,
`/healthz` добавляет `backup: late`, а контейнер становится `unhealthy`.

Копии лежат на диске доски. Настройте [второе место](#второе-место-для-копий) или регулярно уносите их. **Храните с ними
`.env`**: без `TASKBOARD_SECRET_KEY` токены git и секреты второго шага не прочитать.

```bash
docker compose cp pgbackup:/backups ./doska-pg-backups
```

**На новом компьютере** верните `.env` и внесите копии, затем восстановите базу и вложения:

```bash
docker compose up -d --wait postgres pgbackup
# роль доски появляется вместе с пустой схемой, без неё дамп не загрузить
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose cp ./doska-pg-backups/. pgbackup:/backups/
```

**Восстановите** дамп в новую базу и проверьте её. Если шаг не прошёл, `DROP DATABASE taskboard_restore` и заново.

```bash
docker compose run --rm --no-deps pgbackup once prerestore   # то, что есть сейчас
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'CREATE DATABASE taskboard_restore' -c 'REVOKE TEMPORARY ON DATABASE taskboard_restore FROM PUBLIC'
docker compose run --rm --no-deps --entrypoint pg_restore pgbackup \
  -h postgres -U taskboard_owner -d taskboard_restore --no-owner --exit-on-error --single-transaction \
  /backups/taskboard-YYYYMMDD-HHMMSS.dump
docker compose exec -T postgres psql -U taskboard_owner -d taskboard_restore -c 'SELECT count(*) FROM tasks'
```

Затем поменяйте имена:

```bash
docker compose stop doska pgbackup
docker compose exec -T postgres psql -U taskboard_owner -d postgres -v ON_ERROR_STOP=1 \
  -c 'ALTER DATABASE taskboard RENAME TO taskboard_old' -c 'ALTER DATABASE taskboard_restore RENAME TO taskboard'
docker compose up -d   # накатывает миграции на дамп старше образа
# когда прежняя база не нужна, самое позднее перед следующим восстановлением
docker compose exec -T postgres psql -U taskboard_owner -d postgres -c 'DROP DATABASE taskboard_old'
```

**Вложения**, если потерян том `taskboard-data` или дамп старше двух недель (с `deploy/compose.yaml` том называется
`doska-data`):

```bash
docker run --rm -v doska_pgbackups:/backups:ro -v taskboard-data:/data alpine sh -c '
  mkdir -p /data/attachments && cp -r /backups/attachments/. /data/attachments/ && chown 65532:65532 /data && chown -R 65532:65532 /data/attachments'
```

**После восстановления** пароли, токены, входы и отключённые пользователи такие, как в копии: отзовите, смените и отключите
заново то, что сделали после неё. Подключите программы запуска и снова выберите, кто может запускать.

**Копия снята иначе** (снимок тома, скопированные файлы): до старта выполните
`docker compose run --rm --no-deps doska -restored`. Иначе ждавшие запуски поднимут агентов, а отозванные токены программ
запуска заработают. Если забыли, остановите доску, выполните команду, запустите доску и остановите уже запущенное на
компьютерах программ.

## Второе место для копий

Дампы и вложения уходят в папку или по SSH, зашифрованные вашим открытым ключом. **Закрытый ключ храните отдельно от доски и
в двух экземплярах**: в дампах есть всё, а без ключа они бесполезны.

1. На своём компьютере сделайте ключ. `backup.pub.asc` положите в папку `offsite/` рядом с `compose.yaml`.

   ```bash
   gpg --quick-gen-key "doska backup" default default never
   gpg --armor --output backup.pub.asc --export "doska backup"
   gpg --armor --output doska-backup-secret.asc --export-secret-keys "doska backup"
   ```

2. Подготовьте место, по папке на доску, с пустым файлом `.doska-backups`; без него ничего не отправляется.

   - Папка: `touch /mnt/nas/doska/.doska-backups`. Сервис пишет от имени `root`. После подключения диска выполните
     `docker compose restart pgoffsite`.
   - SSH: сделайте ключ и добавьте `offsite/id.pub` в `~/.ssh/authorized_keys` на том компьютере, лучше как
     `restrict,command="internal-sftp" ssh-ed25519 …`. Другой порт: `ssh-keyscan -p ПОРТ` и `BACKUP_SECOND_SSH_PORT`.

     ```bash
     ssh-keygen -t ed25519 -N "" -f offsite/id
     ssh-keyscan -t ed25519 nas.example > offsite/known_hosts   # сверьте отпечаток с сервером
     ```

3. В `.env`, затем `docker compose up -d`:

   ```bash
   COMPOSE_PROFILES=offsite
   BACKUP_SECOND_DIR=/mnt/nas/doska
   # или: BACKUP_SECOND_SSH=keeper@nas.example:doska-copies
   ```

4. Проверьте: `docker compose exec pgoffsite bash /tools/pg-second.sh once`, потом `docker compose logs pgoffsite`.
5. Попробуйте команду `fetch` ниже в пустой том (`-v doska_fetch_test:/restore`). Затем удалите том, копия в нём не
   зашифрована (`docker volume rm doska_fetch_test`), и уберите закрытый ключ с этого компьютера.

Сервис раз в 10 минут досылает недостающее, хранит там `PG_BACKUP_KEEP` дампов и через 26 часов предупреждает так же, как
суточная копия (`second backup: late`). Для нового ключа дайте новую пустую папку, а старый ключ храните, пока храните
старую. Чтобы выключить, уберите строки из `.env`, выполните `docker compose --profile offsite rm -sf pgoffsite`, затем
`docker compose up -d`.

### Восстановление из второго места

Нужны файлы доски, `.env`, закрытый ключ и доступ к месту (папка или `offsite/` с ключом SSH).

```bash
docker compose up -d --wait postgres      # без pgbackup: он снял бы копию пустой доски
docker compose run --rm --no-deps migrate
docker compose run --rm --no-deps approle
docker compose run --rm --no-deps -v /путь/к/doska-backup-secret.asc:/restore-key.asc:ro \
  -v doska_pgbackups:/restore pgoffsite fetch
```

Для более старой копии добавьте имя: `fetch taskboard-YYYYMMDD-HHMMSS.dump`. Затем восстановите, как в разделе
[Резервные копии](#резервные-копии), без `prerestore`, вместе с вложениями.

## Переход с SQLite

Последняя версия, которая умеет перенести `taskboard.db` в Postgres, - git-тег `sqlite-last`:

1. Если вы уже запускали эту версию, удалите созданную ею пустую базу:
   `docker compose down && docker volume rm doska_pgdata`. **Никогда не делайте этого с доской, на которой работали.**
2. `git checkout sqlite-last`
3. Выполните раздел «Postgres» из `docs/setup.ru.md` той версии (`scripts/pg-import.sh check`, `dry`, `apply`) и проверьте
   доску.
4. `git checkout master && docker compose up -d --build`. Не удаляйте `taskboard.db` из тома `taskboard-data`, пока не
   убедитесь.

Образ, опубликованный до 0.9.0, хранил файл в томе `doska-data`. Остановите старую доску, склонируйте репозиторий,
скопируйте том, затем выполните шаги и дальше пользуйтесь `compose.yaml` из клона:

```bash
docker run --rm -v doska-data:/from:ro -v taskboard-data:/to alpine cp -a /from/. /to/
```

## Импорт из CSV

«Настройки → Рабочее пространство → Импорт», для глобальных администраторов: до 20 МБ и 10 000 задач. Выгрузка Jira
распознаётся сама; у другой таблицы сопоставьте колонки. Ничего не пишется, пока вы не подтвердите предпросмотр, а в нём
названо всё, что не перенести.

- Не переносятся вложения, учёт работ, история, свои поля и спринты.
- `PROJ-123` сохраняет номер, если проект ещё не выдавал номеров и у всех ключей его префикс. Иначе он становится прежним
  ключом задачи.
- Комментарии принадлежат тому, кто запустил импорт; первая строка называет исходного автора и дату.
- Повторный импорт в тот же проект пропускает задачи, которые там уже есть.
- Пределы: 50 меток на задачу, 500 новых меток и 200 новых версий на файл, 64 КБ на комментарий.

## Версии и выпуски

Имя ветки начинается с того, что изменение значит для версии:

| Ветка | До 1.0 | С 1.0 |
|---|---|---|
| `breaking/` | минорная: 0.9.0 → 0.10.0 | мажорная |
| `feature/` | патч: 0.9.0 → 0.9.1 | минорная |
| `fix/` | патч | патч |
| `chore/` | версия не меняется | версия не меняется |

`scripts/version.sh` печатает следующую версию, `scripts/version.sh snapshot` - версию рабочей копии.

- **Выпуск:** поставьте `release` в `internal/view/version.go`, напишите заметки о выпуске, слейте, отправьте тег `vX.Y.Z`,
  запустите `scripts/publish.sh`.
- **Снимок:** `scripts/snapshot.sh [коммит]` собирает образы; `PUSH=1` публикует коммит из origin/master и переносит тег
  `snapshot`.
- Перед публикацией идут тесты, если `CHECKED` не называет этот коммит.

## Обновление

```bash
docker compose stop doska
docker compose run --rm --no-deps pgbackup once preupdate
git pull && docker compose up -d --build
```

С опубликованным образом последняя строка - `docker compose pull && docker compose up -d`. `scripts/deploy.sh` делает всё
это сам.

**Чтобы вернуться**, [восстановите](#резервные-копии) этот дамп и запустите прежний образ; на базе новее он не стартует.

- После `scripts/deploy.sh`: сначала `docker tag doska:previous doska:local`, затем восстановите его `predeploy-*.dump`.
- С опубликованным образом: задайте в `DOSKA_TAG` прежнюю версию.
- Версии, вышедшей до создаваемых паролей базы, нужен и её `compose.yaml`.

### С версии раньше 0.9.0

- До обновления задайте пароль `owner`. Всем придётся один раз войти заново.
- Доска без токена больше не открыта, и на `127.0.0.1` тоже.
- Часовой пояс теперь UTC. Прежний печатает `docker compose exec postgres printenv TZ`; впишите его в `TZ` в `.env`.
- Вместо REST `/api/v1/projects/{key}/git/github` теперь `.../git/repos`, а для токена
  `/api/v1/git/servers/{server}/token`.

### Обновление Go и образов

Они закреплены. Измените одним коммитом обе строки `FROM` в `Dockerfile` (digest:
`docker buildx imagetools inspect <образ>`) и `toolchain` в `go.mod`. `scripts/deploy.sh` и `scripts/publish.sh`
останавливаются, если `scripts/vulncheck.sh` нашёл достижимую уязвимость (код 3) или не смог проверить (код 2).
