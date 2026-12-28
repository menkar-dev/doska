# Схема данных доски: текущая и целевая

Приложение к `docs/architecture-data-driven.md` (DOSKA-90). Часть 1 — что лежит в базе сейчас (SQLite, 25 миграций
`schema.go`, `master` 5d0692c). Часть 2 — целевая схема на Postgres: словари, реестр полей, JSONB, пользователи и
права (DOSKA-94), журналы. Целевая схема — проект на ревью владельцу, а не готовый DDL: имена и типы уточняются в
карточках.

## 1. Текущая схема (SQLite, `user_version` = 25)

25 таблиц и 2 представления. Все даты и время — `TEXT` (ISO 8601), булевы — `INTEGER 0/1`. Колонка «Мигр.» —
номер миграции, где появилось.

### 1.1. Задачи

**`tasks`** — карточка.

| Колонка | Тип | Ограничения | Мигр. |
|---|---|---|---|
| id | INTEGER | PK | 1 |
| title | TEXT | NOT NULL, 1–200 символов | 1 |
| description | TEXT | NOT NULL, ≤ 64 КБ | 1 |
| status_id | INTEGER | NOT NULL, FK → workflow_statuses(id); статус из процесса проекта задачи — проверка слоя статусов при записи (`issue.StatusInProject`), не триггер; текстового `status` больше нет (№32; был до №31 включительно) | 31, 32 |
| project | TEXT | NOT NULL, FK → projects(key) ON DELETE RESTRICT (№32; до неё — триггеры №31); пустого проекта нет, как и в Postgres | 1, 3, 32 |
| priority | INTEGER | NOT NULL DEFAULT 2, **CHECK 0–3** | 1 |
| assignee | TEXT | NOT NULL DEFAULT `''` | 1 |
| assignee_id | INTEGER | FK → users(id) **SET NULL**; set by triggers when the text `assignee` changes and matches `users.author` | 44 |
| refs | TEXT | ≤ 64 КБ | 1 |
| due | TEXT | дата или NULL | 1 |
| points | INTEGER | **CHECK IN (1,2,3,5,8,13)** или NULL | 1 |
| hours | REAL | > 0 или NULL | 1 |
| value | INTEGER | **CHECK 1–5** или NULL | 1 |
| rank | TEXT | NOT NULL UNIQUE, алфавит `0-9a-z` | 1 |
| search | TEXT | документ для поиска (нижний регистр) | 1 |
| created_at, updated_at | TEXT | NOT NULL | 1 |
| done_at | TEXT | | 1 |
| type | TEXT | NOT NULL DEFAULT `'task'`, **CHECK IN (task, bug, story, epic, subtask)** | 5 |
| seq | INTEGER | номер в проекте, > 0 | 5 |
| fix_version | INTEGER | FK → versions(id) ON DELETE SET NULL; триггер: версия своего проекта | 6 |
| sprint | INTEGER | FK → sprints(id) ON DELETE SET NULL | 7 |
| remaining_min | INTEGER | 0–600000 | 9 |
| start_date | TEXT | дата; триггер: не позже `due` | 18 |
| next_sprint | INTEGER | NOT NULL DEFAULT 0 — ждёт ещё не заведённый спринт (`sprint` тогда NULL) | 41 |

Индексы: `tasks_status_id(status_id)`, `tasks_project(project)`, `tasks_type(type)`, `tasks_fix_version`, `tasks_sprint`,
уникальный `tasks_project_seq(project, seq) WHERE seq IS NOT NULL`.

**`task_tags`** (task_id FK → tasks CASCADE, tag FK → labels(key) CASCADE; PK (task_id, tag); индекс по tag).

**`task_links`** (id PK, kind **CHECK IN (blocks, parent, relates_to, duplicates)**, src, dst FK → tasks CASCADE,
created_at; UNIQUE (kind, src, dst); `src <> dst`; у `relates_to` `src < dst`). Индексы: уникальный
`task_links_one_parent(dst) WHERE kind = 'parent'`, `task_links_dst(dst, kind)`.

**`task_keys`** (key PK, task_id FK → tasks CASCADE) — прежние ключи задач после переноса и смены префикса.

### 1.2. Процессы, проекты, метки

| Таблица | Колонки | Ключи и ограничения |
|---|---|---|
| `workflows` | id, name, is_default, created_at, updated_at | PK id; UNIQUE name; частичный уникальный индекс «один по умолчанию» |
| `workflow_statuses` | id (№31), workflow_id, key, label, color, category, wip, pos, waits_owner (№14), queue (№23) | PK id (AUTOINCREMENT — номер статуса не переиспользуется); UNIQUE (workflow_id, key); FK → workflows CASCADE; **category CHECK IN (backlog, active, waiting, done, cancelled)** |
| `workflow_transitions` | workflow_id, from_key, to_key | PK все три; составные FK → workflow_statuses CASCADE; `from <> to` |
| `projects` | key, name, color, workflow_id, archived_at, created_at, prefix (№5), next_seq (№5) | PK key; FK → workflows; UNIQUE prefix; триггер: нельзя удалить проект с задачами |
| `labels` | key, name, color, description, created_at | PK key |

### 1.3. Спринты, релизы, время

| Таблица | Колонки | Ключи и ограничения |
|---|---|---|
| `sprints` | id, name, goal, state, start_date, end_date, capacity, committed, started_at, completed_at, created_at, scope_points | PK id; UNIQUE name; **state CHECK IN (planned, active, closed)**; уникальный индекс «один active» (№24: спринт общий на все проекты) |
| `sprint_burndown` | sprint_id, day, scope, remaining | PK (sprint_id, day); FK → sprints CASCADE |
| `sprint_tasks` | sprint_id, task_id, points, category | PK (sprint_id, task_id); FK → sprints CASCADE; **task_id без FK намеренно** — замороженный состав закрытого спринта |
| `versions` | id, project, name, description, start_date, release_date, status, released_at, created_at | PK id; FK → projects CASCADE; UNIQUE (project, name); status CHECK IN (unreleased, released) |
| `worklogs` | id, task_id, author, minutes, day, comment, created_at, delta_min | PK id; FK → tasks CASCADE; minutes 1–1440; индекс (task_id, day) |

### 1.4. Журнал, уведомления, вложения

| Таблица | Колонки | Ключи и ограничения |
|---|---|---|
| `entries` | id, task_id, kind, author, text, at, edited_at, deleted_at, deleted_by | PK id; FK → tasks **CASCADE**; kind CHECK IN (comment, event); триггер: события, автор, задача и время не меняются; индексы (task_id, id), (author, id) |
| `entry_revisions` | id, entry_id, text, author, at, action, purged_at, purged_by | PK id; FK → entries CASCADE; action CHECK IN (edit, delete); триггеры: история не меняется и не удаляется (кроме стирания текста владельцем) |
| `audit` | id, at, author, subject, text | PK id |
| `watchers` | task_id, who, since | PK (task_id, who); FK → tasks CASCADE; заполняется триггерами |
| `notifications` | id, who, task_id, entry_id, kind, at, read_at | PK id; FK → tasks, entries CASCADE; UNIQUE (who, entry_id); kind CHECK IN (watch, mention); создаются триггером на вставку в `entries` |
| `attachments` | id, task_id, name, mime, size, sha256, author, created_at | PK id; FK → tasks CASCADE; индексы (task_id, id), (sha256) |
| `attachment_orphans` | sha256, since | PK sha256; заполняется триггером при удалении вложения |

### 1.5. Служебные

| Таблица | Колонки | Назначение |
|---|---|---|
| `sessions` | id, created_at, expires_at | сессии интерфейса; **пользователя нет** |
| `saved_filters` | id, name, name_key (UNIQUE), jql, author, created_at, updated_at | именованные запросы JQL |
| `flow_daily` | project, day, category, tasks, points, approx | PK (project, day, category); ежедневные срезы для cumulative flow |
| `flow_rev` | id = 1, n | счётчик правок, сдвигаемый триггерами на tasks / workflow_statuses / projects |

Представления: **`task_state`** — статус задачи глазами процесса её проекта: процесс — `projects.workflow_id`, статус — по `tasks.status_id` (категория, подпись, цвет, позиция,
флаг очереди, ключ и номер статуса, имя, цвет, архив и префикс проекта); **`sprint_members`** — состав спринта: живые задачи незакрытых
спринтов ∪ `sprint_tasks`.

### 1.6. ER-диаграмма (сейчас)

```mermaid
erDiagram
    workflows ||--o{ workflow_statuses : "статусы"
    workflows ||--o{ workflow_transitions : "переходы"
    workflow_statuses ||--o{ workflow_transitions : "из / в"
    workflows ||--o{ projects : "процесс проекта"
    projects ||--o{ tasks : "project (триггер)"
    projects ||--o{ versions : ""
    versions |o--o{ tasks : "fix_version"
    sprints |o--o{ tasks : "sprint"
    sprints ||--o{ sprint_burndown : ""
    sprints ||--o{ sprint_tasks : "замороженный состав"
    tasks ||--o{ task_tags : ""
    labels ||--o{ task_tags : ""
    tasks ||--o{ task_links : "src"
    tasks ||--o{ task_links : "dst"
    tasks ||--o{ task_keys : "прежние ключи"
    tasks ||--o{ entries : "CASCADE"
    entries ||--o{ entry_revisions : ""
    entries ||--o{ notifications : ""
    tasks ||--o{ notifications : ""
    tasks ||--o{ watchers : ""
    tasks ||--o{ worklogs : ""
    tasks ||--o{ attachments : ""

    tasks {
        int id PK
        text title
        text status "ключ статуса процесса"
        text project FK
        int priority "CHECK 0-3"
        text type "CHECK 5 значений"
        int points "CHECK шкала"
        int value "CHECK 1-5"
        text assignee "строка"
        int sprint FK
        int fix_version FK
        text rank UK
    }
    workflow_statuses {
        int workflow_id PK
        text key PK
        text category "CHECK 5 значений"
        int wip
        int queue
        int waits_owner
    }
    task_links {
        int id PK
        text kind "CHECK 4 значения"
        int src FK
        int dst FK
    }
    entries {
        int id PK
        int task_id FK
        text kind "comment / event"
        text author "из тела запроса"
        text text "свободный текст"
    }
    audit {
        int id PK
        text author
        text subject
        text text
    }
    sessions {
        text id PK
        text expires_at
    }
```

Не связаны ни с чем: `audit`, `sessions`, `saved_filters`, `flow_daily`, `flow_rev`, `attachment_orphans`.

Демо-проект: `demo_state` (одна строка: `pending`/`installed`/`removed` и манифест созданного);
`pending` ставит миграция только новой базе, поэтому на существующей ничего не появляется.

### 1.7. Участники проектов (SQLite №37, Postgres №17)

`project_role_members(project, user_id, group_key, role)`: участник — пользователь или группа, заполнено ровно одно из
двух (CHECK), оба — внешние ключи с `ON DELETE CASCADE`; одна роль на пользователя и на группу в проекте (частичные
уникальные индексы). Строки прежней формы `subject_kind`/`subject`, не указывавшие ни на кого, не переносятся: их число и
содержимое — в логе миграции и в журнале настроек (`project_role_members`).

Известный долг: каскад при удалении пользователя или группы прямо в базе не пересчитывает производную
`project_members` до следующей записи прав. Приложение так не удаляет.

Откат — вместе с прежним бинарём восстановить снимок до миграции: SQLite делает его сам (`premigration-schema-v36-*.db`),
на Postgres — `predeploy-*.dump`. Обратной миграции нет.

### 1.8. Личности входа (SQLite №38, Postgres №18)

`user_identities(provider, subject, user_id, created_at)`, ключ — `(provider, subject)`, `user_id` — внешний ключ с
каскадом. Пробелы по краям `subject` не хранятся и при входе отбрасываются. Миграция даёт людям и владельцу привязку `builtin` по логину; агентам — нет. Откат — тот же снимок, что в 1.7.

### 1.9. Пул агентов (SQLite №39, Postgres №19)

`agent_profiles(user_id, role, alias_of, leased_until, lease_card)` — по строке на агента с ролью в пуле или
объединённого; обе ссылки на `users` с каскадом. `role` — роль в пуле, `alias_of` — основной агент псевдонима,
`leased_until` — до какого времени имя выдано (пусто — свободно), `lease_card` — карточка последней выдачи. Срок
выдачи — строка `fields` с ключом `agent_lease`. Откат — тот же снимок, что в 1.7.

### 1.10. След импорта (SQLite №42, Postgres №21)

`task_imports` — по строке на задачу, заведённую импортом из CSV.

| Колонка | Тип | Ограничения |
|---|---|---|
| task_id | INTEGER | PK, FK → tasks **CASCADE**: удалённая задача при повторном импорте создаётся снова |
| project | TEXT | NOT NULL, FK → projects CASCADE — проект, в который импортировали |
| source | TEXT | NOT NULL: `jira` или `csv` |
| orig_key, orig_id | TEXT | NOT NULL DEFAULT `''` — ключ и числовой id в источнике |
| imported_at | TEXT | NOT NULL |
| hashes | TEXT | JSON: отпечатки импортированных значений по полям (для будущего обновления) |

### 1.11. Assignee link (SQLite №44, Postgres №24)

`tasks.assignee_id` stands next to the text `assignee`; triggers keep it for every writer. Only a change of the text
links, so a user created later does not inherit issues that already carry the name (assign again). Names with no user
are listed in the audit log by the migration. `me`, `mine` and `currentUser()` mean the signed-in user or the holder of
a personal token (matched by the link); the shared token and a board without logins mean the owner (matched by name).

### 1.12. Rights split from edit (SQLite №45, Postgres №25)

| Right | Allows |
|---|---|
| `assign` | assign anyone and unassign; includes `take` |
| `take` | take an unassigned issue for oneself and drop one's own |
| `plan` | priority, value, start and due dates, sprint, backlog order, release, moving to another project (which still needs `create` there) |
| `edit` | the rest: title, description, references, type, labels, estimate, checklists, fields, parent, links, files, work |

A status change needs `transition`, a comment with a change needs `comment`; initial values on creation stay under
`create`. The migration gives every role that had `edit` the three new rights, so effective rights do not change. The
checks cover REST, MCP, the UI, bulk edits, commands and undo; the shared token and a board without logins are not
checked.

Уникальный индекс `task_imports_key(project, orig_key) WHERE orig_key <> ''`. Откат — тот же снимок, что в 1.7.

### 1.13. Запуски агентов (SQLite №43, Postgres №22)

Договор — `docs/agent-launch.ru.md`. `launch_projects(project, enabled, run_limit)` — включение и предел; строки нет —
выключено. `runners(id, name, prefix, hash, created_by, created_at, last_seen_at, revoked_at)` — программы запуска с
токеном `dsr_`, `runner_projects(runner_id, project)` — в какие проекты добавлены. `agent_runs(id, task_id, project,
agent, role, state, note, started_by, stopped_by, runner_id, claim_hash, created_at, claimed_at, running_at, ended_at,
leased_until)` — запуски; `project` — на момент запуска. Второй идущий запуск карточки не даёт завести частичный
уникальный индекс `agent_runs_active`. `note` с `@` — код причины от доски, без него — текст программы.
`launch_people(user_id, allowed_by, allowed_at)` — администраторы, которым владелец разрешил запускать.
`launch_home(id = 1, home, restored_at)` — по ней доска при старте узнаёт базу из копии: снимок SQLite несёт
`home = 'copy'`, в Postgres `home` — номера таблицы и транзакции, записавшей строку, после `pg_restore` они другие.
Обновление Postgres до новой основной версии (`pg_upgrade`) доска тоже может принять за восстановление: тогда токены
программ выдаются заново.
Откат — тот же снимок, что в 1.7.

## 2. Целевая схема (Postgres)

Соглашения: время — `timestamptz`, даты — `date`, булевы — `boolean`, идентификаторы — `bigint GENERATED BY DEFAULT AS
IDENTITY` (с сохранением существующих значений при переносе: BY DEFAULT, а не ALWAYS — перенос данных вставляет прежние id, затем двигает последовательность; DOSKA-124), структурные значения — `jsonb`. Ссылочная целостность —
внешними ключами вместо триггеров «нет такого проекта». Две роли БД: владелец схемы (миграции, DDL, чистка аудита) и
приложение.

Легенда «Откуда»: **есть** — переносится как есть; **изм.** — меняется; **нов.** — новая (в скобках карточка).

### 2.1. Задачи

**`tasks`** (изм.)

| Колонка | Тип | Изменение |
|---|---|---|
| id, title, description, refs, rank, seq, created_at, updated_at, done_at, due, start_date, hours, remaining_min | — | как есть, родные типы |
| project | text | FK → projects(key); `''` заменяется на NULL |
| status | text | как есть (ключ статуса процесса проекта) |
| **status_since** | timestamptz | нов. (DOSKA-122): когда встала в текущий статус |
| type | text | CHECK снят → **FK → issue_types(key)** (DOSKA-92, 96) |
| priority | int | CHECK снят → **FK → priorities(id)** (DOSKA-92, 97) |
| points, value | int | CHECK-перечисления сняты; шкала — в `fields.config` (DOSKA-97) |
| assignee | text | **FK → users(key)**, NULL вместо `''` (DOSKA-99) |
| sprint, fix_version | bigint | как есть |
| **custom** | jsonb NOT NULL DEFAULT `'{}'` | нов. (DOSKA-92, 95): значения кастомных полей по ключу поля |
| **cf_<ключ>** | text / numeric, GENERATED ALWAYS AS (…) STORED | нов. (DOSKA-100): по одной на поле с флагом `hot` |
| search | — | `tsvector` или `text` + `pg_trgm` (решает DOSKA-75) |

Индексы: существующие btree; **`tasks_custom` — GIN (`custom jsonb_path_ops`)**; btree на каждую `cf_*`; btree
`(project, status)`, `(sprint)`, `(assignee)` под доску и фильтрацию по видимым проектам.

**`task_links`** (изм.): `kind` — либо `'parent'` (иерархия, движок), либо FK → `link_types(key)`; прочее как есть.
`task_tags`, `task_keys` — есть.

### 2.2. Словари и реестр полей (нов., DOSKA-92)

| Таблица | Колонки | Ключи |
|---|---|---|
| `issue_types` | key, name, name_key, icon, color, level smallint (0/1/2), aliases text[], pos | PK key |
| `project_issue_types` | project, type, is_default | PK (project, type); FK → projects, issue_types |
| `priorities` | id, key, name, name_key, color, pos, is_default, aliases text[] | PK id; UNIQUE key; один is_default |
| `link_types` | key, outward, inward, symmetric, acyclic, blocking, no_mutual | PK key |
| `fields` | key, name, name_key, type, system, storage, config jsonb, hot, aliases text[], pos, archived_at | PK key; CHECK type из восьми пользовательских и системных |
| `field_config` | project, issue_type, field, on_create, on_view, required, pos | PK (project, issue_type, field); `''` = любой; FK field → fields (DOSKA-102) |

### 2.3. Процессы и доска

| Таблица | Изменение |
|---|---|
| `workflows` | изм.: + `initial_status`, `sprint_enter_status`, `sprint_leave_status` (DOSKA-108) |
| `workflow_statuses`, `workflow_transitions` | есть; `category` остаётся CHECK — словарь движка |
| `workflow_rules` | нов. (DOSKA-103): id, workflow_id FK, from_key, to_key, to_category, kind (condition / validator / post), rule, params jsonb, mode (block / warn), pos |
| `projects` | изм.: + `permission_scheme` FK (DOSKA-114) |
| `boards` | нов. (DOSKA-20, 104): id, project (NULL = все проекты), name, config jsonb (columns, lanes, card_fields, sections), updated_at |
| `labels`, `versions`, `sprints`, `sprint_burndown`, `sprint_tasks`, `worklogs`, `saved_filters`, `flow_daily` | есть; `flow_daily` и `sprint_burndown` становятся кэшем поверх событий (DOSKA-122); `flow_rev` уходит |

### 2.4. Пользователи и права (нов., DOSKA-99, DOSKA-94)

| Таблица | Колонки | Ключи |
|---|---|---|
| `users` | key, name, kind (owner / agent / human / system), active, login, global_role (admin / user), password_hash, provider, external_subject, created_at, last_seen_at | PK key; UNIQUE login; UNIQUE (provider, external_subject) |
| `api_tokens` | id, user_key, name, prefix, hash bytea, created_at, last_used_at, expires_at, revoked_at | PK id; FK → users; UNIQUE prefix |
| `sessions` | изм.: + user_key FK → users | PK id |
| `groups`, `group_members` | key, name / group_key, user_key | PK key / PK (group_key, user_key) |
| `roles` | key, name, name_key | PK key |
| `permission_schemes` | id, name, is_default | PK id |
| `scheme_grants` | scheme_id, permission, role_key | PK все три; `permission` — CHECK из словаря движка (browse, create, edit, assign, take, plan, transition, comment, delete, manage_sprints, administer) |
| `project_members` | project, subject_kind (user / group), subject, role_key | PK (project, subject_kind, subject, role_key) |

`password_hash` и `external_subject` зависят от выбора провайдера (DOSKA-111): встроенный — первое, OIDC — второе,
гибрид — оба.

### 2.5. Журналы (нов., DOSKA-119–122)

**`comments`** — из `entries WHERE kind = 'comment'` с сохранением id.

| Колонка | Тип |
|---|---|
| id | bigint PK |
| task_id | bigint FK → tasks ON DELETE CASCADE |
| author | text FK → users |
| body | text |
| created_at, edited_at, deleted_at | timestamptz |
| deleted_by | text |

`comment_revisions` — прежняя `entry_revisions`.

**`task_events`** — только дописывание.

| Колонка | Тип | Смысл |
|---|---|---|
| id | bigint PK | |
| at | timestamptz NOT NULL | |
| task_id | bigint NOT NULL | **без FK**: событие переживает задачу |
| task_key | text | ключ на момент события |
| project | text | проект на момент события — для фильтрации по правам |
| actor | text NOT NULL | пользователь из токена или сессии |
| via | text | ui / rest / mcp / shared / migration |
| op | text | created, field, status, link_added, link_removed, comment_added, comment_edited, comment_deleted, attachment, worklog, deleted |
| field | text | ключ поля реестра |
| old, new | jsonb | у статуса — `{"key":…, "category":…}` |
| batch_id | uuid | общая операция (bulk, команда, планирование) |
| request_id | uuid | один HTTP-запрос |
| legacy_text | text | исходный текст перенесённого события |

Индексы: `(task_id, id)`; `(project, at)`; частичный `(task_id, at) WHERE op = 'status'`; `(batch_id)`.

**`audit_events`** — только дописывание.

| Колонка | Тип | Смысл |
|---|---|---|
| id, at, actor, via, request_id | | как выше |
| area | text | workflow, project, label, dictionary, field, screen, board, sprint, version, user, token, permission, auth, backup, config |
| action | text | create, update, delete, grant, revoke, login, login_failed, purge … |
| subject | text | что именно: ключ или id |
| old, new | jsonb | без секретов |
| ip | inet | для входов |
| legacy_text | text | перенесённые строки `audit` |

Индексы: `(area, at)`, `(actor, at)`.

Права роли приложения на `task_events` и `audit_events`: только `INSERT, SELECT`.

`notifications` (изм.): вместо `entry_id` — `event_id` (→ task_events) или `comment_id` (→ comments), ровно одно из
двух. `watchers`, `attachments`, `attachment_orphans` — есть; авторы — FK → users.

### 2.6. ER-диаграмма (цель)

```mermaid
erDiagram
    workflows ||--o{ workflow_statuses : ""
    workflows ||--o{ workflow_transitions : ""
    workflows ||--o{ workflow_rules : "условия, валидаторы, пост-функции"
    workflows ||--o{ projects : ""
    permission_schemes ||--o{ projects : "схема прав"
    permission_schemes ||--o{ scheme_grants : ""
    roles ||--o{ scheme_grants : ""
    roles ||--o{ project_members : ""
    projects ||--o{ project_members : ""
    users ||--o{ project_members : "напрямую"
    groups ||--o{ project_members : "через группу"
    groups ||--o{ group_members : ""
    users ||--o{ group_members : ""
    users ||--o{ api_tokens : ""
    users ||--o{ sessions : ""
    projects ||--o{ tasks : ""
    projects ||--o{ project_issue_types : ""
    issue_types ||--o{ project_issue_types : ""
    issue_types ||--o{ tasks : "type"
    priorities ||--o{ tasks : "priority"
    users |o--o{ tasks : "assignee"
    sprints |o--o{ tasks : ""
    versions |o--o{ tasks : ""
    projects ||--o{ versions : ""
    projects |o--o{ boards : "NULL = все проекты"
    fields ||--o{ field_config : "экран"
    projects |o--o{ field_config : ""
    issue_types |o--o{ field_config : ""
    tasks ||--o{ task_links : "src / dst"
    link_types |o--o{ task_links : "kind, кроме parent"
    tasks ||--o{ task_tags : ""
    labels ||--o{ task_tags : ""
    tasks ||--o{ comments : "CASCADE"
    comments ||--o{ comment_revisions : ""
    tasks ||..o{ task_events : "без FK — события переживают задачу"
    users ||--o{ task_events : "actor"
    users ||--o{ audit_events : "actor"
    tasks ||--o{ worklogs : ""
    tasks ||--o{ attachments : ""
    tasks ||--o{ watchers : ""
    task_events |o--o{ notifications : ""
    comments |o--o{ notifications : ""

    tasks {
        bigint id PK
        text project FK
        text status
        timestamptz status_since
        text type FK
        int priority FK
        text assignee FK
        int points
        jsonb custom "GIN jsonb_path_ops"
        text cf_hot "GENERATED STORED, btree"
        text rank UK
    }
    fields {
        text key PK
        text type "text number date user select multiselect checklist link"
        bool system
        text storage "column / custom / relation"
        jsonb config "варианты, шкала, шаблон чек-листа"
        bool hot
    }
    field_config {
        text project PK
        text issue_type PK
        text field PK
        bool on_create
        bool on_view
        bool required
        int pos
    }
    issue_types {
        text key PK
        text name
        smallint level "2 контейнер, 1 обычный, 0 подзадача"
    }
    priorities {
        int id PK
        text key UK
        int pos
    }
    link_types {
        text key PK
        text outward
        text inward
        bool blocking
        bool acyclic
        bool symmetric
    }
    workflow_rules {
        bigint id PK
        bigint workflow_id FK
        text from_key
        text to_key
        text to_category
        text kind
        text rule "имя из каталога"
        jsonb params
        text mode "block / warn"
    }
    boards {
        bigint id PK
        text project FK
        jsonb config "columns, lanes, card_fields, sections"
    }
    users {
        text key PK
        text login UK
        text kind
        text global_role
        text password_hash "встроенный провайдер"
        text external_subject "OIDC"
    }
    api_tokens {
        bigint id PK
        text user_key FK
        text prefix UK
        bytea hash
        timestamptz last_used_at
        timestamptz revoked_at
    }
    scheme_grants {
        bigint scheme_id PK
        text permission PK "словарь движка"
        text role_key PK
    }
    project_members {
        text project PK
        text subject_kind PK
        text subject PK
        text role_key PK
    }
    task_events {
        bigint id PK
        timestamptz at
        bigint task_id
        text project
        text actor FK
        text op
        text field
        jsonb old
        jsonb new
        uuid batch_id
        uuid request_id
        text legacy_text
    }
    audit_events {
        bigint id PK
        timestamptz at
        text actor FK
        text area
        text action
        text subject
        jsonb old
        jsonb new
    }
    comments {
        bigint id PK
        bigint task_id FK
        text author FK
        text body
    }
```

## 3. Что куда переезжает

| Сейчас | Цель | Карточка |
|---|---|---|
| CHECK `type IN (…)` + `taskTypes` в Go | `issue_types`, `project_issue_types` | DOSKA-92, 96 |
| CHECK `priority 0–3` + `ParsePriority` | `priorities` | DOSKA-92, 97 |
| CHECK `points IN (…)`, `value 1–5` | `fields.config` системных полей | DOSKA-97 |
| CHECK `kind IN (…)` + `switch` в links.go | `link_types` (кроме `parent`) | DOSKA-92, 98 |
| константа `owner`, строки-авторы | `users` | DOSKA-99, 112 |
| — | `fields`, `tasks.custom`, `cf_*` | DOSKA-92, 95, 100 |
| — | `field_config` | DOSKA-102 |
| — | `workflow_rules`, настройки спринта у процесса | DOSKA-103, 108 |
| — | `boards` | DOSKA-20, 104 |
| `entries` (comment) + `entry_revisions` | `comments` + `comment_revisions` | DOSKA-119, 120 |
| `entries` (event) | `task_events` | DOSKA-119, 120 |
| `audit` | `audit_events` | DOSKA-119, 120, 121 |
| `flow_rev` + триггеры | уходит; `flow_daily` — кэш | DOSKA-122 |
| `sessions` без пользователя, общий токен | `sessions.user_key`, `api_tokens` | DOSKA-112, 113 |
| — | `roles`, `groups`, `permission_schemes`, `scheme_grants`, `project_members` | DOSKA-114 |
